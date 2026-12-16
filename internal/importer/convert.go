package importer

import (
	"fmt"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
)

const wildcard = "*"

// project converts an AppProject.
func (c *converter) project(d *unstructured.Unstructured) *gitopsv1alpha1.Project {
	name := d.GetName()
	obj := "Project/" + name
	c.projects[name] = true
	spec := d.Object["spec"]
	s, _ := spec.(map[string]any)

	p := &gitopsv1alpha1.Project{
		TypeMeta:   metav1.TypeMeta{APIVersion: gitopsv1alpha1.GroupVersion.String(), Kind: "Project"},
		ObjectMeta: c.meta(name),
	}
	p.Spec.Description, _, _ = unstructured.NestedString(d.Object, "spec", "description")

	for _, u := range strings1(s, "sourceRepos") {
		switch {
		case u == wildcard:
			p.Spec.SourceRepositories = append(p.Spec.SourceRepositories, wildcard)
		case strings.Contains(u, wildcard):
			c.add(Warning, obj, "source repository pattern %q is not supported: list the repositories one by one", u)
		default:
			p.Spec.SourceRepositories = append(p.Spec.SourceRepositories, c.repo(u).Name)
		}
	}

	for _, dest := range mapList(s, "destinations") {
		cluster := c.clusterFor(obj, str(dest, "name"), str(dest, "server"))
		if cluster == "" {
			continue
		}
		ns := str(dest, "namespace")
		if ns == "" {
			ns = wildcard
		}
		p.Spec.Destinations = append(p.Spec.Destinations, gitopsv1alpha1.ProjectDestination{Cluster: cluster, Namespace: ns})
	}

	for _, r := range mapList(s, "clusterResourceWhitelist") {
		if k := str(r, "kind"); k != "" {
			p.Spec.ClusterResources = append(p.Spec.ClusterResources, k)
		}
	}
	for _, field := range []string{"clusterResourceBlacklist", "namespaceResourceWhitelist", "namespaceResourceBlacklist", "syncWindows", "orphanedResources", "signatureKeys"} {
		if _, ok := s[field]; ok {
			c.add(Warning, obj, "%s is not supported and was not imported", field)
		}
	}

	for _, r := range mapList(s, "roles") {
		if role := c.role(obj, name, r); role != nil {
			p.Spec.Roles = append(p.Spec.Roles, *role)
		}
	}
	return p
}

// role converts a project role, reading its Casbin style policies.
func (c *converter) role(obj, project string, r map[string]any) *gitopsv1alpha1.ProjectRole {
	roleName := str(r, "name")
	subject := fmt.Sprintf("proj:%s:%s", project, roleName)
	var perms []string
	for _, line := range strings1(r, "policies") {
		f := splitPolicy(line)
		if len(f) < 6 || f[0] != "p" || f[1] != subject {
			c.add(Warning, obj, "role %q: policy %q was not understood and was skipped", roleName, line)
			continue
		}
		resource, action, object, effect := f[2], f[3], f[4], f[5]
		switch {
		case effect != "allow":
			c.add(Warning, obj, "role %q: deny policies are not supported (%q)", roleName, line)
		case resource != "applications" && resource != wildcard:
			c.add(Warning, obj, "role %q: policy on %q is not supported (%q)", roleName, resource, line)
		case object != wildcard && object != project+"/"+wildcard:
			// A narrower object would grant more than ArgoCD did: refuse to widen it.
			c.add(Warning, obj, "role %q: policy limited to %q cannot be expressed per application; skipped (%q). Use role environments instead", roleName, object, line)
		default:
			perm := ""
			switch action {
			case "get":
				perm = auth.PermView
			case "sync":
				perm = auth.PermSync
			case wildcard:
				perm = auth.PermAdmin
			default:
				c.add(Warning, obj, "role %q: action %q has no ProaCD equivalent (%q)", roleName, action, line)
			}
			if perm != "" && !slices.Contains(perms, perm) {
				perms = append(perms, perm)
			}
		}
	}
	groups := strings1(r, "groups")
	switch {
	case len(perms) == 0:
		c.add(Warning, obj, "role %q has no permission that could be imported; it was left out", roleName)
		return nil
	case len(groups) == 0:
		c.add(Warning, obj, "role %q has no groups, so nobody holds it; it was left out", roleName)
		return nil
	}
	c.add(Info, obj, "role %q: ArgoCD's project-wide policies became permissions %v; environment limits and the approve permission must be added by hand", roleName, perms)
	return &gitopsv1alpha1.ProjectRole{Name: roleName, Groups: groups, Permissions: perms}
}

// splitPolicy splits "p, a, b" into trimmed fields.
func splitPolicy(line string) []string {
	parts := strings.Split(line, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// application converts an Application. It returns nil when the Application
// cannot be expressed.
func (c *converter) application(d *unstructured.Unstructured) client.Object {
	name := d.GetName()
	obj := kindApplication + "/" + name
	s, _ := d.Object["spec"].(map[string]any)

	if _, ok := s["sources"]; ok {
		c.add(Error, obj, "applications with several sources are not supported; skipped")
		return nil
	}
	src, _ := s["source"].(map[string]any)
	if src == nil {
		c.add(Error, obj, "has no source; skipped")
		return nil
	}
	if str(src, "chart") != "" {
		c.add(Error, obj, "charts from a Helm repository are not supported yet; put the chart in Git. Skipped")
		return nil
	}
	repoURL := str(src, "repoURL")
	if repoURL == "" {
		c.add(Error, obj, "source has no repoURL; skipped")
		return nil
	}
	dest, _ := s["destination"].(map[string]any)
	cluster := c.clusterFor(obj, str(dest, "name"), str(dest, "server"))
	if cluster == "" {
		return nil
	}

	project := str(s, "project")
	if project == "" {
		project = defaultName
	}
	revision := str(src, "targetRevision")
	if revision == "" {
		revision = "HEAD"
	}
	path := str(src, "path")
	if path == "" {
		path = "."
	}
	app := &gitopsv1alpha1.Application{
		TypeMeta:   metav1.TypeMeta{APIVersion: gitopsv1alpha1.GroupVersion.String(), Kind: kindApplication},
		ObjectMeta: c.meta(name),
		Spec: gitopsv1alpha1.ApplicationSpec{
			Project: project,
			Source: gitopsv1alpha1.ApplicationSource{
				Repository: c.repo(repoURL).Name, Path: path, TargetRevision: revision,
			},
			Destination: gitopsv1alpha1.ApplicationDestination{Cluster: cluster, Namespace: str(dest, "namespace")},
		},
	}

	c.source(obj, src, app)
	c.syncPolicy(obj, s, app)

	for _, f := range d.GetFinalizers() {
		if strings.Contains(f, "resources-finalizer.argocd.argoproj.io") {
			c.add(Warning, obj, "ArgoCD deleted the deployed resources with this application; ProaCD does not yet, so deleting it leaves them in place")
		}
	}
	if _, ok := s["ignoreDifferences"]; ok {
		c.add(Warning, obj, "ignoreDifferences is not supported and was not imported; ProaCD only compares the fields your manifests set")
	}
	return app
}

func (c *converter) source(obj string, src map[string]any, app *gitopsv1alpha1.Application) {
	if h, ok := src["helm"].(map[string]any); ok {
		app.Spec.Source.Type = "Helm"
		helm := &gitopsv1alpha1.HelmSource{ReleaseName: str(h, "releaseName"), ValueFiles: strings1(h, "valueFiles")}
		if helm.ReleaseName != "" || len(helm.ValueFiles) > 0 {
			app.Spec.Source.Helm = helm
		}
		for _, f := range []string{"parameters", "values", "valuesObject", "fileParameters", "passCredentials", "skipCrds", "version", "namespace", "kubeVersion", "apiVersions"} {
			if v, ok := h[f]; ok && !isEmpty(v) {
				c.add(Warning, obj, "helm.%s is not supported and was not imported: move it into a values file in Git", f)
			}
		}
	}
	if k, ok := src["kustomize"].(map[string]any); ok {
		app.Spec.Source.Type = "Kustomize"
		for f, v := range k {
			if !isEmpty(v) {
				c.add(Warning, obj, "kustomize.%s is not supported and was not imported: put it in kustomization.yaml", f)
			}
		}
	}
	if dir, ok := src["directory"].(map[string]any); ok {
		app.Spec.Source.Type = "Directory"
		for f, v := range dir {
			if !isEmpty(v) {
				c.add(Warning, obj, "directory.%s is not supported and was not imported", f)
			}
		}
	}
	if _, ok := src["plugin"]; ok {
		c.add(Warning, obj, "config management plugins are not supported; the application was imported without it and will not render the same")
	}
}

func (c *converter) syncPolicy(obj string, s map[string]any, app *gitopsv1alpha1.Application) {
	sp, _ := s["syncPolicy"].(map[string]any)
	if sp == nil {
		return
	}
	if a, ok := sp["automated"].(map[string]any); ok {
		app.Spec.SyncPolicy = &gitopsv1alpha1.SyncPolicy{Automated: &gitopsv1alpha1.AutomatedSync{
			Prune: boolean(a, "prune"), SelfHeal: boolean(a, "selfHeal"),
		}}
		if boolean(a, "allowEmpty") {
			c.add(Warning, obj, "allowEmpty is not supported and was not imported")
		}
	}
	for _, opt := range strings1(sp, "syncOptions") {
		if strings.EqualFold(opt, "CreateNamespace=true") {
			c.add(Warning, obj, "CreateNamespace=true is not supported: add a Namespace manifest to the application")
		} else {
			c.add(Warning, obj, "sync option %q is not supported and was not imported", opt)
		}
	}
	for _, f := range []string{"retry", "managedNamespaceMetadata"} {
		if _, ok := sp[f]; ok {
			c.add(Warning, obj, "syncPolicy.%s is not supported and was not imported", f)
		}
	}
}

// --- helpers for reading untyped maps -------------------------------------

func str(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func boolean(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}

func strings1(m map[string]any, key string) []string {
	var out []string
	list, _ := m[key].([]any)
	for _, v := range list {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func mapList(m map[string]any, key string) []map[string]any {
	var out []map[string]any
	list, _ := m[key].([]any)
	for _, v := range list {
		if mm, ok := v.(map[string]any); ok {
			out = append(out, mm)
		}
	}
	return out
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}
