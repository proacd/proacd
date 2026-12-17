// Package importer converts ArgoCD resources into ProaCD resources.
//
// It works on manifests, not on a live cluster: export them with kubectl and
// feed them in. Credentials are never read or copied. Whatever ProaCD cannot
// express is reported instead of being dropped silently.
package importer

import (
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

// Level of a finding.
type Level string

// Levels, from least to most serious.
const (
	// Info is something the user should know but needs no action.
	Info Level = "info"
	// Warning is a setting that was not carried over or needs a manual step.
	Warning Level = "warning"
	// Error is a resource that was skipped.
	Error Level = "error"
)

// Finding is one thing the user should look at.
type Finding struct {
	Level   Level
	Object  string // for example "Application/web"
	Message string
}

func (f Finding) String() string {
	return fmt.Sprintf("%s: %s: %s", f.Level, f.Object, f.Message)
}

// Options configure the import.
type Options struct {
	// Namespace is the namespace of the hub, which receives the repositories, projects and clusters. Default
	// "proacd-system". Each application goes to the namespace of its project.
	Namespace string
	// ClusterNames maps an ArgoCD destination server URL to a ProaCD Cluster name.
	ClusterNames map[string]string
}

// Result is the outcome of an import.
type Result struct {
	// Objects are the ProaCD resources, ordered so that dependencies come first.
	Objects  []client.Object
	Findings []Finding
}

// HasErrors says whether any resource was skipped.
func (r *Result) HasErrors() bool {
	return slices.ContainsFunc(r.Findings, func(f Finding) bool { return f.Level == Error })
}

const (
	inClusterName   = "in-cluster"
	argoGroup       = "argoproj.io"
	defaultName     = "default"
	hubNamespace    = "proacd-system"
	kindApplication = "Application"
	kindSecret      = "Secret"
	repoGit         = "git"
)

// Parse reads every document of a (multi-document) YAML or JSON stream.
// Kubernetes Lists are unwrapped.
func Parse(r io.Reader) ([]*unstructured.Unstructured, error) {
	dec := utilyaml.NewYAMLOrJSONDecoder(r, 4096)
	var out []*unstructured.Unstructured
	for {
		var raw map[string]any
		if err := dec.Decode(&raw); err != nil {
			if err == io.EOF {
				return out, nil
			}
			return nil, fmt.Errorf("reading manifests: %w", err)
		}
		if len(raw) == 0 {
			continue
		}
		u := &unstructured.Unstructured{Object: raw}
		if strings.HasSuffix(u.GetKind(), "List") {
			items, _, _ := unstructured.NestedSlice(raw, "items")
			for _, it := range items {
				if m, ok := it.(map[string]any); ok {
					out = append(out, &unstructured.Unstructured{Object: m})
				}
			}
			continue
		}
		out = append(out, u)
	}
}

type converter struct {
	opts     Options
	res      *Result
	repos    map[string]string // URL -> Repository name
	repoObjs map[string]*gitopsv1alpha1.Repository
	clusters map[string]string // server URL -> Cluster name
	known    map[string]bool   // Cluster names that will exist
	names    map[string]string // used names -> URL, to avoid collisions
	projects map[string]bool
}

// Convert turns ArgoCD resources into ProaCD resources.
func Convert(docs []*unstructured.Unstructured, opts Options) *Result {
	if opts.Namespace == "" {
		opts.Namespace = hubNamespace
	}
	c := &converter{
		opts: opts, res: &Result{},
		repos: map[string]string{}, repoObjs: map[string]*gitopsv1alpha1.Repository{},
		clusters: map[string]string{}, known: map[string]bool{inClusterName: true},
		names: map[string]string{}, projects: map[string]bool{},
	}
	for server, name := range opts.ClusterNames {
		c.clusters[normalizeServer(server)] = name
		c.known[name] = true
	}

	var clusterSecrets, repoSecrets, projects, apps []*unstructured.Unstructured
	for _, d := range docs {
		switch {
		case d.GetKind() == kindSecret && d.GetLabels()["argocd.argoproj.io/secret-type"] == "cluster":
			clusterSecrets = append(clusterSecrets, d)
		case d.GetKind() == kindSecret && slices.Contains([]string{"repository", "repo-creds"}, d.GetLabels()["argocd.argoproj.io/secret-type"]):
			repoSecrets = append(repoSecrets, d)
		case d.GetKind() == "AppProject" && strings.HasPrefix(d.GetAPIVersion(), argoGroup):
			projects = append(projects, d)
		case d.GetKind() == kindApplication && strings.HasPrefix(d.GetAPIVersion(), argoGroup):
			apps = append(apps, d)
		case d.GetKind() == "ApplicationSet":
			c.add(Error, "ApplicationSet/"+d.GetName(), "ApplicationSets are not supported; create the Applications it generates instead")
		case d.GetKind() == kindSecret:
			// Not an ArgoCD secret. Never touch it.
		default:
			c.add(Info, d.GetKind()+"/"+d.GetName(), "ignored: not an ArgoCD resource ProaCD imports")
		}
	}

	for _, s := range clusterSecrets {
		c.cluster(s)
	}
	for _, s := range repoSecrets {
		c.repoSecret(s)
	}
	projectObjs := make([]client.Object, 0, len(projects))
	var appObjs []client.Object
	for _, p := range projects {
		projectObjs = append(projectObjs, c.project(p))
	}
	for _, a := range apps {
		if o := c.application(a); o != nil {
			appObjs = append(appObjs, o)
		}
	}

	// Order: clusters, repositories, projects, applications.
	clusters := c.res.Objects
	repoObjs := make([]client.Object, 0, len(c.repoObjs))
	for _, repoURL := range sortedKeys(c.repoObjs) {
		repoObjs = append(repoObjs, c.repoObjs[repoURL])
	}
	c.res.Objects = slices.Concat(clusters, repoObjs, projectObjs, appObjs)

	for _, a := range appObjs {
		p := a.(*gitopsv1alpha1.Application).Spec.Project
		if !c.projects[p] {
			c.projects[p] = true // report once
			c.add(Warning, "Project/"+p, "is used by an application but was not in the input; export it with `kubectl get appproject` or create it")
		}
	}
	return c.res
}

func (c *converter) add(l Level, object, format string, args ...any) {
	c.res.Findings = append(c.res.Findings, Finding{Level: l, Object: object, Message: fmt.Sprintf(format, args...)})
}

func (c *converter) meta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Namespace: c.opts.Namespace}
}

// cluster turns an ArgoCD cluster Secret into a Cluster, without its credentials.
func (c *converter) cluster(s *unstructured.Unstructured) {
	name, server := secretField(s, "name"), secretField(s, "server")
	obj := "Cluster/" + name
	if name == "" || server == "" {
		c.add(Warning, "Secret/"+s.GetName(), "cluster secret without name or server; skipped")
		return
	}
	k8sName := k8sName(name)
	c.clusters[normalizeServer(server)] = k8sName
	if isInCluster(server) {
		c.add(Info, obj, "the cluster the hub runs in is always available as %q", inClusterName)
		c.clusters[normalizeServer(server)] = inClusterName
		return
	}
	c.known[k8sName] = true
	c.res.Objects = append(c.res.Objects, &gitopsv1alpha1.Cluster{
		TypeMeta:   metav1.TypeMeta{APIVersion: gitopsv1alpha1.GroupVersion.String(), Kind: "Cluster"},
		ObjectMeta: c.meta(k8sName),
		Spec:       gitopsv1alpha1.ClusterSpec{DisplayName: name},
	})
	c.add(Warning, obj, "credentials are not imported on purpose: install the ProaCD agent in this cluster and register it with the token of the new Cluster")
}

// repoSecret turns an ArgoCD repository Secret into a Repository, without its credentials.
func (c *converter) repoSecret(s *unstructured.Unstructured) {
	if s.GetLabels()["argocd.argoproj.io/secret-type"] == "repo-creds" {
		c.add(Warning, "Secret/"+s.GetName(), "credential templates are not imported: create a Secret with username/password or token for each Repository")
		return
	}
	u := secretField(s, "url")
	if u == "" {
		return
	}
	if t := secretField(s, "type"); t != "" && t != repoGit {
		c.add(Warning, "Secret/"+s.GetName(), "repository type %q is not supported yet; skipped", t)
		return
	}
	r := c.repo(u)
	if secretField(s, "insecure") == "true" {
		r.Spec.InsecureSkipTLSVerify = true
	}
	if secretField(s, "username") != "" || secretField(s, "password") != "" || secretField(s, "sshPrivateKey") != "" {
		r.Spec.SecretRef = &gitopsv1alpha1.SecretReference{Name: r.Name + "-credentials"}
		c.add(Warning, "Repository/"+r.Name, "credentials are not imported on purpose: create the Secret %q with the keys username and password (or token)", r.Name+"-credentials")
		if secretField(s, "sshPrivateKey") != "" {
			c.add(Error, "Repository/"+r.Name, "SSH keys are not supported: use an HTTPS URL with a token")
		}
	}
}

// repo returns the Repository for a URL, creating it on first use.
func (c *converter) repo(rawURL string) *gitopsv1alpha1.Repository {
	if https, ok := sshToHTTPS(rawURL); ok {
		c.add(Warning, "Repository/"+repoName(https), "SSH URL %q was changed to %s: ProaCD reads Git over HTTPS with a token", rawURL, https)
		rawURL = https
	}
	if r, ok := c.repoObjs[rawURL]; ok {
		return r
	}
	name := repoName(rawURL)
	for base, i := name, 2; ; i++ {
		if other, taken := c.names[name]; !taken || other == rawURL {
			break
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	c.names[name] = rawURL
	c.repos[rawURL] = name
	r := &gitopsv1alpha1.Repository{
		TypeMeta:   metav1.TypeMeta{APIVersion: gitopsv1alpha1.GroupVersion.String(), Kind: "Repository"},
		ObjectMeta: c.meta(name),
		Spec:       gitopsv1alpha1.RepositorySpec{URL: rawURL, Type: repoGit},
	}
	c.repoObjs[rawURL] = r
	return r
}

// clusterFor maps an ArgoCD destination to a ProaCD cluster name.
func (c *converter) clusterFor(obj, name, server string) string {
	switch {
	case name != "":
		if name == inClusterName {
			return inClusterName
		}
		n := k8sName(name)
		if !c.known[n] {
			c.known[n] = true
			c.add(Warning, obj, "cluster %q must be registered in ProaCD with an agent", n)
		}
		return n
	case server != "":
		if isInCluster(server) {
			return inClusterName
		}
		key := normalizeServer(server)
		if n, ok := c.clusters[key]; ok {
			return n
		}
		n := serverName(server)
		c.clusters[key] = n
		c.known[n] = true
		c.add(Warning, obj, "server %s has no known name; using cluster %q. Register it with an agent, or pass --cluster %s=<name>", server, n, server)
		return n
	}
	c.add(Error, obj, "destination has neither a cluster name nor a server")
	return ""
}

var nonName = regexp.MustCompile(`[^a-z0-9.-]+`)

func k8sName(s string) string {
	s = nonName.ReplaceAllString(strings.ToLower(s), "-")
	s = strings.Trim(s, "-.")
	if len(s) > 63 {
		s = strings.Trim(s[:63], "-.")
	}
	if s == "" {
		return "unnamed"
	}
	return s
}

// repoName builds a readable Repository name from its URL.
func repoName(raw string) string {
	s := strings.TrimSuffix(strings.TrimSuffix(raw, "/"), ".git")
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		s = u.Hostname() + u.Path
	} else if i := strings.Index(s, "@"); i >= 0 { // git@host:org/repo
		s = strings.Replace(s[i+1:], ":", "/", 1)
	}
	return k8sName(strings.ReplaceAll(s, ".", "-"))
}

// sshToHTTPS rewrites git@host:org/repo(.git) and ssh://git@host/org/repo as HTTPS URLs.
func sshToHTTPS(raw string) (string, bool) {
	var host, path string
	switch {
	case strings.HasPrefix(raw, "ssh://"):
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return "", false
		}
		host, path = u.Hostname(), strings.TrimPrefix(u.Path, "/")
	case !strings.Contains(raw, "://") && strings.Contains(raw, "@") && strings.Contains(raw, ":"):
		rest := raw[strings.Index(raw, "@")+1:]
		host, path, _ = strings.Cut(rest, ":")
	default:
		return "", false
	}
	if !strings.HasSuffix(path, ".git") {
		path += ".git"
	}
	return "https://" + host + "/" + path, true
}

func serverName(server string) string {
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		return k8sName(u.Hostname())
	}
	return k8sName(server)
}

func normalizeServer(s string) string { return strings.TrimSuffix(strings.TrimSpace(s), "/") }

func isInCluster(server string) bool {
	switch normalizeServer(server) {
	case "https://kubernetes.default.svc", "https://kubernetes.default.svc.cluster.local", "kubernetes.default.svc":
		return true
	}
	return false
}

// secretField reads a field of a Secret from data (base64) or stringData.
func secretField(s *unstructured.Unstructured, key string) string {
	if v, ok, _ := unstructured.NestedString(s.Object, "stringData", key); ok {
		return v
	}
	v, _, _ := unstructured.NestedString(s.Object, "data", key)
	if v == "" {
		return ""
	}
	return decodeBase64(v)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
