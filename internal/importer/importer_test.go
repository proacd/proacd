package importer

import (
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

const argoExport = `
apiVersion: v1
kind: List
items:
- apiVersion: argoproj.io/v1alpha1
  kind: AppProject
  metadata: {name: shop, namespace: argocd}
  spec:
    description: Online shop
    sourceRepos: ["https://github.com/acme/shop-config.git", "https://github.com/acme/charts"]
    destinations:
    - {server: "https://kubernetes.default.svc", namespace: "*"}
    - {name: prod, namespace: shop}
    clusterResourceWhitelist:
    - {group: "", kind: Namespace}
    - {group: rbac.authorization.k8s.io, kind: ClusterRole}
    syncWindows:
    - {kind: deny, schedule: "0 22 * * *", duration: 8h}
    roles:
    - name: developer
      groups: [shop-devs]
      policies:
      - p, proj:shop:developer, applications, get, shop/*, allow
      - p, proj:shop:developer, applications, sync, shop/*, allow
      - p, proj:shop:developer, applications, delete, shop/*, allow
    - name: lead
      groups: [shop-leads]
      policies:
      - p, proj:shop:lead, applications, *, shop/*, allow
    - name: ci
      policies:
      - p, proj:shop:ci, applications, sync, shop/*, allow
    - name: narrow
      groups: [x]
      policies:
      - p, proj:shop:narrow, applications, sync, shop/web, allow
    - name: blocker
      groups: [y]
      policies:
      - p, proj:shop:blocker, applications, sync, shop/*, deny
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: web
  namespace: argocd
  finalizers: [resources-finalizer.argocd.argoproj.io]
spec:
  project: shop
  source:
    repoURL: https://github.com/acme/shop-config.git
    path: apps/web
    targetRevision: main
    helm:
      releaseName: web
      valueFiles: [values-prod.yaml]
      parameters:
      - {name: image.tag, value: v1}
  destination: {name: prod, namespace: shop}
  syncPolicy:
    automated: {prune: true, selfHeal: true}
    syncOptions: [CreateNamespace=true]
    retry: {limit: 5}
  ignoreDifferences:
  - {group: apps, kind: Deployment, jsonPointers: [/spec/replicas]}
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: api, namespace: argocd}
spec:
  project: shop
  source:
    repoURL: git@github.com:acme/shop-config.git
    path: apps/api
    kustomize: {namePrefix: x-}
  destination: {server: "https://kubernetes.default.svc/", namespace: shop}
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: chart-app, namespace: argocd}
spec:
  project: shop
  source: {repoURL: "https://charts.example.com", chart: nginx, targetRevision: 1.2.3}
  destination: {name: in-cluster, namespace: x}
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: multi, namespace: argocd}
spec:
  project: shop
  sources: [{repoURL: "https://a", path: a}, {repoURL: "https://b", path: b}]
  destination: {name: in-cluster, namespace: x}
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: orphan, namespace: argocd}
spec:
  project: missing
  source: {repoURL: "https://github.com/acme/other", path: .}
  destination: {server: "https://10.0.0.5:6443", namespace: o}
---
apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata: {name: fleet, namespace: argocd}
spec: {}
---
apiVersion: v1
kind: Secret
metadata:
  name: repo-shop
  namespace: argocd
  labels: {argocd.argoproj.io/secret-type: repository}
stringData:
  url: https://github.com/acme/shop-config.git
  username: bot
  password: TOP-SECRET-PASSWORD
---
apiVersion: v1
kind: Secret
metadata:
  name: cluster-prod
  namespace: argocd
  labels: {argocd.argoproj.io/secret-type: cluster}
stringData:
  name: prod
  server: https://10.0.0.5:6443
  config: '{"bearerToken":"TOP-SECRET-TOKEN"}'
---
apiVersion: v1
kind: ConfigMap
metadata: {name: argocd-cm, namespace: argocd}
`

func convert(t *testing.T, opts Options) *Result {
	t.Helper()
	docs, err := Parse(strings.NewReader(argoExport))
	if err != nil {
		t.Fatal(err)
	}
	return Convert(docs, opts)
}

func find[T client.Object](r *Result, name string) T {
	var zero T
	for _, o := range r.Objects {
		if t, ok := o.(T); ok && o.GetName() == name {
			return t
		}
	}
	return zero
}

func has(r *Result, level Level, object, contains string) bool {
	for _, f := range r.Findings {
		if f.Level == level && f.Object == object && strings.Contains(f.Message, contains) {
			return true
		}
	}
	return false
}

func TestApplication(t *testing.T) {
	r := convert(t, Options{Namespace: "gitops"})
	t.Run("helm application", func(t *testing.T) { checkWeb(t, r) })
	t.Run("kustomize application", func(t *testing.T) { checkAPI(t, r) })
	t.Run("what cannot be imported", func(t *testing.T) { checkSkipped(t, r) })
}

func checkWeb(t *testing.T, r *Result) {
	web := find[*gitopsv1alpha1.Application](r, "web")
	if web == nil {
		t.Fatal("web was not imported")
	}
	if web.Namespace != "proj-shop" || web.Spec.Project != "shop" || web.Spec.Destination.Cluster != "prod" ||
		web.Spec.Destination.Namespace != "shop" || web.Spec.Source.Path != "apps/web" ||
		web.Spec.Source.TargetRevision != "main" || web.Spec.Source.Type != "Helm" ||
		web.Spec.Source.Repository != "github-com-acme-shop-config" {
		t.Errorf("web = %+v", web.Spec)
	}
	if h := web.Spec.Source.Helm; h == nil || h.ReleaseName != "web" || len(h.ValueFiles) != 1 || h.ValueFiles[0] != "values-prod.yaml" {
		t.Errorf("helm = %+v", web.Spec.Source.Helm)
	}
	if sp := web.Spec.SyncPolicy; sp == nil || sp.Automated == nil || !sp.Automated.Prune || !sp.Automated.SelfHeal {
		t.Errorf("syncPolicy = %+v", web.Spec.SyncPolicy)
	}
	if web.Spec.DeletionPolicy != "Delete" {
		t.Errorf("the ArgoCD resources finalizer became deletionPolicy %q, want Delete", web.Spec.DeletionPolicy)
	}
	if !web.Spec.SyncPolicy.CreateNamespace {
		t.Error("CreateNamespace=true was not carried over")
	}
	for _, want := range []string{"helm.parameters", "syncPolicy.retry", "ignoreDifferences"} {
		if !has(r, Warning, "Application/web", want) {
			t.Errorf("web: no warning about %s", want)
		}
	}
}

func checkAPI(t *testing.T, r *Result) {
	api := find[*gitopsv1alpha1.Application](r, "api")
	if api == nil || api.Spec.Destination.Cluster != "in-cluster" || api.Spec.Source.Type != "Kustomize" ||
		api.Spec.Source.TargetRevision != "HEAD" {
		t.Fatalf("api = %+v", api)
	}
	// An SSH URL is rewritten to HTTPS, so it is the same repository as the HTTPS one.
	if api.Spec.Source.Repository != "github-com-acme-shop-config" {
		t.Errorf("api repository = %q", api.Spec.Source.Repository)
	}
	if !has(r, Warning, "Repository/github-com-acme-shop-config", "SSH URL") {
		t.Error("the SSH rewrite must be reported")
	}
	if !has(r, Warning, "Application/api", "kustomize.namePrefix") {
		t.Error("api: kustomize options must be reported")
	}
}

func checkSkipped(t *testing.T, r *Result) {
	for _, skipped := range []string{"chart-app", "multi"} {
		if find[*gitopsv1alpha1.Application](r, skipped) != nil {
			t.Errorf("%s must be skipped", skipped)
		}
		if !has(r, Error, "Application/"+skipped, "") {
			t.Errorf("%s: no error", skipped)
		}
	}
	if !r.HasErrors() || !has(r, Error, "ApplicationSet/fleet", "not supported") {
		t.Error("an ApplicationSet must be reported as an error")
	}
}

func TestClustersAndServers(t *testing.T) {
	r := convert(t, Options{})
	prod := find[*gitopsv1alpha1.Cluster](r, "prod")
	if prod == nil || prod.Spec.DisplayName != "prod" || prod.Namespace != "proacd-system" {
		t.Fatalf("prod cluster = %+v", prod)
	}
	if find[*gitopsv1alpha1.Cluster](r, "in-cluster") != nil {
		t.Error("in-cluster is built in and must not be created")
	}
	if !has(r, Warning, "Cluster/prod", "credentials are not imported") {
		t.Error("the agent step must be explained")
	}

	// An application that points to the server URL of the registered cluster uses its name.
	orphan := find[*gitopsv1alpha1.Application](r, "orphan")
	if orphan == nil || orphan.Spec.Destination.Cluster != "prod" {
		t.Errorf("orphan = %+v", orphan)
	}
	if !has(r, Warning, "Project/missing", "was not in the input") {
		t.Error("a missing project must be reported")
	}

	// Without a cluster secret, a server needs a name chosen by the user.
	docs, _ := Parse(strings.NewReader(argoExport))
	only := docs[:0]
	for _, d := range docs {
		if d.GetKind() != "Secret" || d.GetName() != "cluster-prod" {
			only = append(only, d)
		}
	}
	r = Convert(only, Options{ClusterNames: map[string]string{"https://10.0.0.5:6443/": "eu-west"}})
	if o := find[*gitopsv1alpha1.Application](r, "orphan"); o == nil || o.Spec.Destination.Cluster != "eu-west" {
		t.Errorf("--cluster mapping ignored: %+v", o)
	}
	r = Convert(only, Options{})
	if o := find[*gitopsv1alpha1.Application](r, "orphan"); o == nil || o.Spec.Destination.Cluster != "10.0.0.5" ||
		!has(r, Warning, "Application/orphan", "--cluster") {
		t.Errorf("unknown server: %+v %v", o, r.Findings)
	}
}

func TestProject(t *testing.T) {
	r := convert(t, Options{})
	p := find[*gitopsv1alpha1.Project](r, "shop")
	if p == nil {
		t.Fatal("project not imported")
	}
	if p.Spec.Description != "Online shop" || len(p.Spec.SourceRepositories) != 2 {
		t.Errorf("spec = %+v", p.Spec)
	}
	if len(p.Spec.Destinations) != 2 || p.Spec.Destinations[0].Cluster != "in-cluster" || p.Spec.Destinations[0].Namespace != "*" ||
		p.Spec.Destinations[1].Cluster != "prod" || p.Spec.Destinations[1].Namespace != "shop" {
		t.Errorf("destinations = %+v", p.Spec.Destinations)
	}
	if got := strings.Join(p.Spec.ClusterResources, ","); got != "Namespace,ClusterRole" {
		t.Errorf("clusterResources = %s", got)
	}

	roles := map[string][]string{}
	for _, role := range p.Spec.Roles {
		roles[role.Name] = role.Permissions
	}
	if got := strings.Join(roles["developer"], ","); got != "view,sync" {
		t.Errorf("developer = %v (delete has no equivalent)", roles["developer"])
	}
	if got := strings.Join(roles["lead"], ","); got != "admin" {
		t.Errorf("lead = %v", roles["lead"])
	}
	for _, left := range []string{"ci", "narrow", "blocker"} {
		if _, ok := roles[left]; ok {
			t.Errorf("role %s must be left out", left)
		}
	}
	for _, want := range []struct{ contains string }{
		{"action \"delete\""}, {"has no groups"}, {"limited to \"shop/web\""}, {"deny policies"}, {"syncWindows"},
	} {
		if !has(r, Warning, "Project/shop", want.contains) {
			t.Errorf("no warning containing %q", want.contains)
		}
	}
}

func TestRepositories(t *testing.T) {
	r := convert(t, Options{})
	repo := find[*gitopsv1alpha1.Repository](r, "github-com-acme-shop-config")
	if repo == nil || repo.Spec.URL != "https://github.com/acme/shop-config.git" || repo.Spec.Type != "git" {
		t.Fatalf("repo = %+v", repo)
	}
	if repo.Spec.SecretRef == nil || repo.Spec.SecretRef.Name != "github-com-acme-shop-config-credentials" {
		t.Errorf("secretRef = %+v", repo.Spec.SecretRef)
	}
	if !has(r, Warning, "Repository/github-com-acme-shop-config", "credentials are not imported") {
		t.Error("the credentials step must be explained")
	}
	if find[*gitopsv1alpha1.Repository](r, "github-com-acme-charts") == nil {
		t.Error("repositories named by a project are imported too")
	}
}

func TestNeverCopiesSecrets(t *testing.T) {
	r := convert(t, Options{})
	out, err := YAML(r.Objects)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"TOP-SECRET-PASSWORD", "TOP-SECRET-TOKEN", "bearerToken", "kind: Secret"} {
		if strings.Contains(string(out), secret) {
			t.Errorf("the output contains %q", secret)
		}
	}
	for _, f := range r.Findings {
		if strings.Contains(f.String(), "TOP-SECRET") {
			t.Errorf("a finding contains a secret: %s", f)
		}
	}
}

func TestYAMLRoundTrip(t *testing.T) {
	r := convert(t, Options{})
	out, err := YAML(r.Objects)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "creationTimestamp") || strings.Contains(s, "status:") {
		t.Errorf("the output has fields a user does not write:\n%s", s)
	}
	docs, err := Parse(strings.NewReader(s))
	if err != nil || len(docs) != len(r.Objects) {
		t.Fatalf("parse: %v (%d docs for %d objects)", err, len(docs), len(r.Objects))
	}
	// Dependencies come first: clusters, repositories, projects, applications.
	order := map[string]int{"Cluster": 0, "Repository": 1, "Project": 2, "Application": 3}
	last := -1
	for _, d := range docs {
		if d.GetAPIVersion() != gitopsv1alpha1.GroupVersion.String() {
			t.Errorf("apiVersion = %s", d.GetAPIVersion())
		}
		if order[d.GetKind()] < last {
			t.Errorf("%s/%s is out of order", d.GetKind(), d.GetName())
		}
		last = order[d.GetKind()]
	}
	var app gitopsv1alpha1.Application
	for _, d := range docs {
		if d.GetKind() == "Application" && d.GetName() == "web" {
			b, _ := d.MarshalJSON()
			if err := yaml.Unmarshal(b, &app); err != nil || app.Spec.Source.Helm == nil {
				t.Errorf("the output cannot be read back: %v", err)
			}
		}
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/acme/repo.git":      "github-com-acme-repo",
		"https://github.com/acme/repo/":         "github-com-acme-repo",
		"git@github.com:acme/repo.git":          "github-com-acme-repo",
		"https://gitlab.example.com:8443/a/b.c": "gitlab-example-com-a-b-c",
	} {
		if got := repoName(in); got != want {
			t.Errorf("repoName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := k8sName("My Cluster_1"); got != "my-cluster-1" {
		t.Errorf("k8sName = %q", got)
	}
	if got := k8sName("###"); got != "unnamed" {
		t.Errorf("k8sName = %q", got)
	}
}

func TestParseErrors(t *testing.T) {
	if docs, err := Parse(strings.NewReader("")); err != nil || len(docs) != 0 {
		t.Errorf("empty input: %v %v", docs, err)
	}
	if _, err := Parse(strings.NewReader("key: [unclosed")); err == nil {
		t.Error("invalid YAML must fail")
	}
}
