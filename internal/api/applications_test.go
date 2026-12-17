package api

import (
	"net/http"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

// What a project holds lives in a namespace of its own; what the hub shares lives in hubNS.
const (
	shopNS   = "proj-shop"
	shopApps = "/api/v1/namespaces/" + shopNS + "/applications"
)

func shopApp(name string) map[string]any {
	return map[string]any{
		"name": name,
		"spec": map[string]any{
			"project":     "shop",
			"source":      map[string]any{"repository": "shop-config", "path": "envs/dev", "targetRevision": "main"},
			"destination": map[string]any{"cluster": "dev", "namespace": "shop"},
			"syncPolicy":  map[string]any{"automated": map[string]any{"prune": true}, "createNamespace": true},
		},
	}
}

func TestProjectAdministratorsCreateApplications(t *testing.T) {
	h := newHub(t)
	code, out := h.do(t, "POST", shopApps, h.as(t, "pam"), shopApp("shop-dev"))
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	var app gitopsv1alpha1.Application
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: shopNS, Name: "shop-dev"}, &app); err != nil {
		t.Fatal(err)
	}
	if app.Spec.Source.Path != "envs/dev" || app.Spec.SyncPolicy == nil || !app.Spec.SyncPolicy.CreateNamespace {
		t.Fatalf("spec = %+v", app.Spec)
	}
	if code, _ := h.do(t, "POST", shopApps, h.as(t, "pam"), shopApp("shop-dev")); code != http.StatusConflict {
		t.Fatalf("a second one with the same name: %d", code)
	}
	if code, _ := h.do(t, "POST", shopApps, h.as(t, "admin"), shopApp("shop-dev-2")); code != http.StatusCreated {
		t.Fatalf("the hub administrator creates too: %d", code)
	}
}

func TestOthersDoNotCreateApplications(t *testing.T) {
	h := newHub(t)
	if code, _ := h.do(t, "POST", shopApps, h.as(t, "dana"), shopApp("x")); code != http.StatusForbidden {
		t.Fatalf("a developer: %d", code)
	}
	// The project "secret" has no role for pam: it does not exist for them.
	body := shopApp("x")
	body["spec"].(map[string]any)["project"] = "secret"
	code, out := h.do(t, "POST", shopApps, h.as(t, "pam"), body)
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "does not exist") {
		t.Fatalf("a project the caller cannot see: %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", shopApps, "", shopApp("x")); code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", code)
	}
}

func TestApplicationsTakeTheDestinationOfTheirEnvironment(t *testing.T) {
	h := newHub(t)
	pam := h.as(t, "pam")
	envs := "/api/v1/namespaces/" + shopNS + "/environments"
	if code, out := h.do(t, "POST", envs, pam, map[string]any{"name": "shop-dev-env", "spec": envSpec("shop", "dev", "shop")}); code != http.StatusCreated {
		t.Fatalf("environment: %d %v", code, out)
	}
	withEnv := func(name, env string) map[string]any {
		body := shopApp(name)
		spec := body["spec"].(map[string]any)
		delete(spec, "destination")
		spec["environment"] = env
		return body
	}
	if code, out := h.do(t, "POST", shopApps, pam, withEnv("shop-env", "shop-dev-env")); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	var app gitopsv1alpha1.Application
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: shopNS, Name: "shop-env"}, &app)
	if app.Spec.Environment != "shop-dev-env" || app.Spec.Destination.Cluster != "dev" || app.Spec.Destination.Namespace != "shop" {
		t.Fatalf("spec = %+v", app.Spec)
	}
	if code, out := h.do(t, "POST", shopApps, pam, withEnv("shop-ghost", "ghost")); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "environment ghost does not exist") {
		t.Fatalf("a missing environment: %d %v", code, out)
	}
	foreign := &gitopsv1alpha1.Environment{ObjectMeta: metav1.ObjectMeta{Name: "foreign", Namespace: shopNS}, Spec: gitopsv1alpha1.EnvironmentSpec{Project: "secret", Cluster: "dev"}}
	if err := h.c.Create(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	if code, out := h.do(t, "POST", shopApps, pam, withEnv("shop-foreign", "foreign")); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "another project") {
		t.Fatalf("an environment of another project: %d %v", code, out)
	}
}

func TestApplicationsSayHowTheyAreApplied(t *testing.T) {
	h := newHub(t)
	pam := h.as(t, "pam")
	create := func(name string, edit func(src map[string]any)) (int, string) {
		body := shopApp(name)
		edit(body["spec"].(map[string]any)["source"].(map[string]any))
		code, out := h.do(t, "POST", shopApps, pam, body)
		msg, _ := out["error"].(string)
		return code, msg
	}
	if code, msg := create("shop-helm", func(s map[string]any) {
		s["type"] = "Helm"
		s["helm"] = map[string]any{"releaseName": " shop ", "valueFiles": []string{" values-dev.yaml ", ""}}
	}); code != http.StatusCreated {
		t.Fatalf("helm: %d %s", code, msg)
	}
	var app gitopsv1alpha1.Application
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: shopNS, Name: "shop-helm"}, &app)
	if app.Spec.Source.Type != "Helm" || app.Spec.Source.Helm == nil || app.Spec.Source.Helm.ReleaseName != "shop" ||
		len(app.Spec.Source.Helm.ValueFiles) != 1 || app.Spec.Source.Helm.ValueFiles[0] != "values-dev.yaml" {
		t.Fatalf("source = %+v", app.Spec.Source)
	}
	// Helm options mean nothing to the other renderers: they are dropped.
	if code, msg := create("shop-kust", func(s map[string]any) {
		s["type"] = "Kustomize"
		s["helm"] = map[string]any{"releaseName": "x"}
	}); code != http.StatusCreated {
		t.Fatalf("kustomize: %d %s", code, msg)
	}
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: shopNS, Name: "shop-kust"}, &app)
	if app.Spec.Source.Helm != nil {
		t.Errorf("helm kept: %+v", app.Spec.Source.Helm)
	}
	for name, edit := range map[string]func(map[string]any){
		"an unknown renderer": func(s map[string]any) { s["type"] = "Jsonnet" },
		"a values file outside": func(s map[string]any) {
			s["type"] = "Helm"
			s["helm"] = map[string]any{"valueFiles": []string{"../x.yaml"}}
		},
		"an absolute values file": func(s map[string]any) {
			s["type"] = "Helm"
			s["helm"] = map[string]any{"valueFiles": []string{"/etc/x.yaml"}}
		},
		"a bad release name": func(s map[string]any) { s["type"] = "Helm"; s["helm"] = map[string]any{"releaseName": "My Release"} },
	} {
		if code, _ := create("shop-bad", edit); code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}
}

func TestApplicationsAreCheckedAgainstTheProject(t *testing.T) {
	h := newHub(t)
	pam := h.as(t, "pam")
	change := func(f func(spec map[string]any)) (int, string) {
		body := shopApp("shop-dev")
		f(body["spec"].(map[string]any))
		code, out := h.do(t, "POST", shopApps, pam, body)
		msg, _ := out["error"].(string)
		return code, msg
	}
	cases := map[string]struct {
		edit func(spec map[string]any)
		want string
	}{
		"repository the project does not allow": {func(s map[string]any) { s["source"].(map[string]any)["repository"] = "other-config" }, "does not allow repository"},
		"cluster the project does not allow":    {func(s map[string]any) { s["destination"].(map[string]any)["cluster"] = "prod" }, "does not allow cluster"},
		"namespace the project does not allow":  {func(s map[string]any) { s["destination"].(map[string]any)["namespace"] = "kube-system" }, "does not allow namespace"},
		"no repository":                         {func(s map[string]any) { s["source"].(map[string]any)["repository"] = "" }, "choose the repository"},
		"a namespace that is not a name":        {func(s map[string]any) { s["destination"].(map[string]any)["namespace"] = "Not A Name" }, "namespace must be"},
	}
	for name, c := range cases {
		code, msg := change(c.edit)
		if code != http.StatusBadRequest || !strings.Contains(msg, c.want) {
			t.Errorf("%s: %d %q, want 400 containing %q", name, code, msg, c.want)
		}
	}
	body := shopApp("Not_A_Name")
	if code, _ := h.do(t, "POST", shopApps, pam, body); code != http.StatusBadRequest {
		t.Errorf("a bad name: %d", code)
	}
}

func TestRepositoriesAndClustersMustExist(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	// The hub administrator may use any repository and cluster, but they must exist.
	proj := h.c
	var p gitopsv1alpha1.Project
	if err := proj.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "shop"}, &p); err != nil {
		t.Fatal(err)
	}
	p.Spec.SourceRepositories = []string{"*"}
	p.Spec.Destinations = []gitopsv1alpha1.ProjectDestination{{Cluster: "*", Namespace: "*"}}
	if err := proj.Update(t.Context(), &p); err != nil {
		t.Fatal(err)
	}
	body := shopApp("x")
	body["spec"].(map[string]any)["source"].(map[string]any)["repository"] = "ghost"
	if code, out := h.do(t, "POST", shopApps, admin, body); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "repository ghost does not exist") {
		t.Fatalf("missing repository: %d %v", code, out)
	}
	body = shopApp("x")
	body["spec"].(map[string]any)["destination"].(map[string]any)["cluster"] = "ghost"
	if code, out := h.do(t, "POST", shopApps, admin, body); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "cluster ghost does not exist") {
		t.Fatalf("missing cluster: %d %v", code, out)
	}
}

func TestChangingAndDeletingApplications(t *testing.T) {
	h := newHub(t)
	pam, dana := h.as(t, "pam"), h.as(t, "dana")
	if code, out := h.do(t, "POST", shopApps, pam, shopApp("shop-dev")); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	path := shopApps + "/shop-dev"

	next := shopApp("")["spec"].(map[string]any)
	next["source"].(map[string]any)["targetRevision"] = "release"
	if code, out := h.do(t, "PUT", path, pam, map[string]any{"spec": next}); code != http.StatusOK {
		t.Fatalf("update: %d %v", code, out)
	}
	var app gitopsv1alpha1.Application
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: shopNS, Name: "shop-dev"}, &app); err != nil || app.Spec.Source.TargetRevision != "release" {
		t.Fatalf("saved: %v %+v", err, app.Spec)
	}

	if code, _ := h.do(t, "PUT", path, dana, map[string]any{"spec": next}); code != http.StatusForbidden {
		t.Errorf("a developer changes: %d", code)
	}
	if code, _ := h.do(t, "DELETE", path, dana, nil); code != http.StatusForbidden {
		t.Errorf("a developer deletes: %d", code)
	}
	next["project"] = "secret"
	if code, out := h.do(t, "PUT", path, pam, map[string]any{"spec": next}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "another project") {
		t.Errorf("moving to another project: %d %v", code, out)
	}
	if code, _ := h.do(t, "PUT", shopApps+"/nope", pam, map[string]any{"spec": next}); code != http.StatusNotFound {
		t.Errorf("unknown application: %d", code)
	}

	if code, _ := h.do(t, "DELETE", path, pam, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := h.do(t, "DELETE", path, pam, nil); code != http.StatusNotFound {
		t.Errorf("delete twice: %d", code)
	}
}

func TestRepositoriesAreListedToThoseWhoCreateApplications(t *testing.T) {
	h := newHub(t)
	for user, want := range map[string]int{"admin": 2, "pam": 2, "dana": 0} {
		code, out := h.do(t, "GET", "/api/v1/repositories", h.as(t, user), nil)
		items, _ := out["items"].([]any)
		if code != http.StatusOK || len(items) != want {
			t.Errorf("%s: %d, %d repositories, want %d", user, code, len(items), want)
		}
		for _, it := range items {
			if _, leaked := it.(map[string]any)["secretRef"]; leaked {
				t.Errorf("how a repository is reached is not listed: %v", it)
			}
		}
	}
}

func TestTheClusterOfTheHubNeedsNoClusterObject(t *testing.T) {
	h := newHub(t)
	var p gitopsv1alpha1.Project
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "shop"}, &p); err != nil {
		t.Fatal(err)
	}
	p.Spec.Destinations = []gitopsv1alpha1.ProjectDestination{{Cluster: "in-cluster", Namespace: "*"}}
	if err := h.c.Update(t.Context(), &p); err != nil {
		t.Fatal(err)
	}
	body := shopApp("shop-local")
	body["spec"].(map[string]any)["destination"].(map[string]any)["cluster"] = "in-cluster"
	if code, out := h.do(t, "POST", shopApps, h.as(t, "pam"), body); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
}
