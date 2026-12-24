package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
)

// tokens maps a bearer token to an identity.
type tokens map[string]auth.Identity

func (t tokens) Verify(_ context.Context, raw string) (auth.Identity, error) {
	if id, ok := t[raw]; ok {
		return id, nil
	}
	return auth.Identity{}, auth.ErrUnauthenticated
}

// ns is the namespace of the project shop; its Project, like the clusters, lives in the namespace of the hub.
const ns = "proj-shop"

func setup(t *testing.T) (*httptest.Server, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := gitopsv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	obj := func(o client.Object, name string) client.Object { o.SetName(name); o.SetNamespace(ns); return o }
	hubObj := func(o client.Object, name string) client.Object { o.SetName(name); o.SetNamespace(hubNS); return o }

	project := hubObj(&gitopsv1alpha1.Project{Spec: gitopsv1alpha1.ProjectSpec{
		Display: &gitopsv1alpha1.ProjectDisplay{Icon: "🛍️", Color: "#f26b3a", IconURL: "https://example.com/shop.png"},
		Roles: []gitopsv1alpha1.ProjectRole{
			{Name: "dev", Groups: []string{"devs"}, Permissions: []string{"sync"}, Environments: []string{"dev"}},
			{Name: "release", Groups: []string{"release"}, Permissions: []string{"approve"}, Environments: []string{"prod"}},
			{Name: "viewer", Groups: []string{"all"}, Permissions: []string{"view"}},
		}}}, "shop")
	app := func(name, cluster string) client.Object {
		return obj(&gitopsv1alpha1.Application{Spec: gitopsv1alpha1.ApplicationSpec{
			Project:     "shop",
			Destination: gitopsv1alpha1.ApplicationDestination{Cluster: cluster, Namespace: "shop"},
		}}, name)
	}
	env := func(name, cluster string) client.Object {
		return obj(&gitopsv1alpha1.Environment{Spec: gitopsv1alpha1.EnvironmentSpec{
			Project: "shop", Cluster: cluster, Namespace: "shop",
		}}, name)
	}
	pipeline := obj(&gitopsv1alpha1.Pipeline{
		Spec: gitopsv1alpha1.PipelineSpec{Project: "shop", Stages: []gitopsv1alpha1.Stage{
			{Name: "dev", Environment: "dev"},
			{Name: "prod", Environment: "prod", Approval: &gitopsv1alpha1.Approval{Required: true, Groups: []string{"release"}}},
		}},
		Status: gitopsv1alpha1.PipelineStatus{Stages: []gitopsv1alpha1.StageStatus{{Name: "prod", Proposal: "abc123"}}},
	}, "shop")

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		project, app("web-dev", "dev"), app("web-prod", "prod"), env("dev", "dev"), env("prod", "prod"), pipeline,
	).Build()

	s := &Server{
		Client:    c,
		Namespace: hubNS,
		Verifier: tokens{
			"ana":   {Subject: "1", Email: "ana@example.com", Groups: []string{"devs", "all"}},
			"rita":  {Subject: "2", Email: "rita@example.com", Groups: []string{"release", "all"}},
			"eva":   {Subject: "3", Email: "eva@example.com", Groups: []string{"all"}},
			"admin": {Subject: "4", Email: "root@example.com", Groups: []string{"platform"}},
			"lia":   {Subject: "5", Email: "lia@example.com", Groups: []string{"release"}},
			"dan":   {Subject: "6", Email: "dan@example.com", Groups: []string{"devs"}},
			"zed":   {Subject: "7", Email: "zed@example.com", Groups: []string{"nobody"}},
		},
		Authorizer: auth.Authorizer{AdminGroups: []string{"platform"}},
		OIDCIssuer: "https://idp.example.com", OIDCClientID: "proacd",
		UI: fstest.MapFS{"index.html": {Data: []byte("<html>ui</html>")}, "assets/app.js": {Data: []byte("js")}},
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv, c
}

func call(t *testing.T, srv *httptest.Server, method, path, token, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAuthentication(t *testing.T) {
	srv, _ := setup(t)
	for name, token := range map[string]string{"no token": "", "unknown token": "nope"} {
		if code, _ := call(t, srv, "GET", "/api/v1/me", token, ""); code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d", name, code)
		}
	}
	// A header that is not a bearer token is not accepted either.
	req, _ := http.NewRequest("GET", srv.URL+"/api/v1/me", nil)
	req.Header.Set("Authorization", "Basic ana")
	resp, _ := http.DefaultClient.Do(req)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("basic auth: status = %d", resp.StatusCode)
	}
}

func TestMe(t *testing.T) {
	srv, _ := setup(t)
	code, out := call(t, srv, "GET", "/api/v1/me", "ana", "")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	if out["hubNamespace"] != "proacd-system" {
		t.Errorf("hubNamespace = %v", out["hubNamespace"])
	}
	projects := out["projects"].([]any)
	if len(projects) != 1 {
		t.Fatalf("projects = %v", projects)
	}
	display, _ := projects[0].(map[string]any)["display"].(map[string]any)
	if display["icon"] != "🛍️" || display["color"] != "#f26b3a" || display["iconURL"] != "https://example.com/shop.png" {
		t.Errorf("display = %v", display)
	}
	perms := projects[0].(map[string]any)["permissions"].([]any)
	if len(perms) != 2 || perms[0] != "view" || perms[1] != "sync" {
		t.Errorf("permissions = %v", perms)
	}

	_, out = call(t, srv, "GET", "/api/v1/me", "lia", "")
	if len(out["projects"].([]any)) != 1 {
		t.Errorf("lia holds approve: %v", out["projects"])
	}
	_, out = call(t, srv, "GET", "/api/v1/me", "admin", "")
	if out[fieldAdmin] != true {
		t.Errorf("admin = %v", out[fieldAdmin])
	}
	if len(out["projects"].([]any)) != 1 || len(out["projects"].([]any)[0].(map[string]any)["permissions"].([]any)) != 5 {
		t.Errorf("an admin holds every permission: %v", out["projects"])
	}
}

func TestSync(t *testing.T) {
	annotation := func(c client.Client, name string) string {
		var a gitopsv1alpha1.Application
		if err := c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, &a); err != nil {
			t.Fatal(err)
		}
		return a.Annotations[controller.AnnotationSync]
	}

	tests := []struct {
		name, token, app string
		code             int
		annotated        bool
	}{
		{"a dev syncs the dev app", "ana", "web-dev", 202, true},
		{"a dev cannot sync the prod app", "ana", "web-prod", 403, false},
		{"a viewer cannot sync", "eva", "web-dev", 403, false},
		{"an admin syncs anything", "admin", "web-prod", 202, true},
		{"unknown app", "ana", "ghost", 404, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, c := setup(t)
			code, _ := call(t, srv, "POST", "/api/v1/namespaces/proj-shop/applications/"+tt.app+"/sync", tt.token, "")
			if code != tt.code {
				t.Errorf("status = %d, want %d", code, tt.code)
			}
			if tt.code != 404 && (annotation(c, tt.app) != "") != tt.annotated {
				t.Errorf("annotation = %q", annotation(c, tt.app))
			}
		})
	}
}

func TestApprove(t *testing.T) {
	path := "/api/v1/namespaces/proj-shop/pipelines/shop/stages/prod/approve"
	annotations := func(c client.Client) map[string]string {
		var p gitopsv1alpha1.Pipeline
		if err := c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: "shop"}, &p); err != nil {
			t.Fatal(err)
		}
		return p.Annotations
	}

	tests := []struct {
		name, token, path, body string
		code                    int
	}{
		{"the releaser approves", "rita", path, `{"proposal":"abc123"}`, 202},
		{"an admin approves", "admin", path, `{"proposal":"abc123"}`, 202},
		{"a developer cannot approve", "ana", path, `{"proposal":"abc123"}`, 403},
		{"a viewer cannot approve", "eva", path, `{"proposal":"abc123"}`, 403},
		{"a change that was not reviewed", "rita", path, `{"proposal":"other"}`, 409},
		{"a stage without approval", "rita", "/api/v1/namespaces/proj-shop/pipelines/shop/stages/dev/approve", `{"proposal":"abc123"}`, 403},
		{"no proposal", "rita", path, `{}`, 400},
		{"unknown field", "rita", path, `{"proposal":"abc123","by":"someone"}`, 400},
		{"unknown stage", "rita", "/api/v1/namespaces/proj-shop/pipelines/shop/stages/nope/approve", `{"proposal":"abc123"}`, 404},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, c := setup(t)
			code, _ := call(t, srv, "POST", tt.path, tt.token, tt.body)
			if code != tt.code {
				t.Fatalf("status = %d, want %d", code, tt.code)
			}
			a := annotations(c)
			approved := a[controller.ApprovalAnnotationPrefix+"prod"] != ""
			if approved != (tt.code == 202) {
				t.Errorf("annotations = %v", a)
			}
			if tt.code == 202 {
				want := map[string]string{"rita": "rita@example.com", "admin": "root@example.com"}[tt.token]
				if got := a[controller.ApproverAnnotationPrefix+"prod"]; got != want {
					t.Errorf("approver = %q, want %q", got, want)
				}
			}
		})
	}

	t.Run("the stage group list applies on top of the project role", func(t *testing.T) {
		srv, c := setup(t)
		// ana holds approve through a second role, but is not in the stage groups.
		var p gitopsv1alpha1.Project
		_ = c.Get(context.Background(), types.NamespacedName{Namespace: hubNS, Name: "shop"}, &p)
		p.Spec.Roles = append(p.Spec.Roles, gitopsv1alpha1.ProjectRole{Name: "extra", Groups: []string{"devs"}, Permissions: []string{"approve"}})
		if err := c.Update(context.Background(), &p); err != nil {
			t.Fatal(err)
		}
		if code, _ := call(t, srv, "POST", path, "ana", `{"proposal":"abc123"}`); code != 403 {
			t.Errorf("status = %d, want 403", code)
		}
	})
}

func names(out map[string]any) []string {
	items := out["items"].([]any)
	n := make([]string, 0, len(items))
	for _, it := range items {
		n = append(n, it.(map[string]any)["metadata"].(map[string]any)["name"].(string))
	}
	return n
}

func TestReadApplications(t *testing.T) {
	srv, _ := setup(t)
	tests := []struct {
		token string
		want  []string
	}{
		{"admin", []string{"web-dev", "web-prod"}},
		{"eva", []string{"web-dev", "web-prod"}}, // an unrestricted viewer sees everything
		{"dan", []string{"web-dev"}},             // a role limited to dev only shows dev
		{"zed", nil},
	}
	for _, tt := range tests {
		t.Run(tt.token, func(t *testing.T) {
			code, out := call(t, srv, "GET", "/api/v1/applications", tt.token, "")
			if code != 200 {
				t.Fatalf("status = %d", code)
			}
			if got := names(out); strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("applications = %v, want %v", got, tt.want)
			}
		})
	}

	if code, _ := call(t, srv, "GET", "/api/v1/namespaces/proj-shop/applications/web-dev", "dan", ""); code != 200 {
		t.Errorf("dan reads web-dev: %d", code)
	}
	for _, name := range []string{"web-prod", "ghost"} {
		if code, _ := call(t, srv, "GET", "/api/v1/namespaces/proj-shop/applications/"+name, "dan", ""); code != 404 {
			t.Errorf("dan reads %s: %d, want 404 without revealing it", name, code)
		}
	}
}

func TestReadPipelinesAndClusters(t *testing.T) {
	srv, c := setup(t)
	if err := c.Create(context.Background(), &gitopsv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "dev", Namespace: hubNS},
	}); err != nil {
		t.Fatal(err)
	}
	_, out := call(t, srv, "GET", "/api/v1/pipelines", "eva", "")
	if got := names(out); len(got) != 1 || got[0] != "shop" {
		t.Errorf("pipelines = %v", got)
	}
	_, out = call(t, srv, "GET", "/api/v1/pipelines", "zed", "")
	if got := names(out); len(got) != 0 {
		t.Errorf("a stranger sees pipelines: %v", got)
	}
	if code, _ := call(t, srv, "GET", "/api/v1/namespaces/proj-shop/pipelines/shop", "zed", ""); code != 404 {
		t.Errorf("a stranger reads a pipeline: %d", code)
	}
	if code, _ := call(t, srv, "GET", "/api/v1/namespaces/proj-shop/pipelines/shop", "eva", ""); code != 200 {
		t.Errorf("a viewer reads a pipeline: %d", code)
	}

	_, out = call(t, srv, "GET", "/api/v1/clusters", "eva", "")
	if got := names(out); len(got) != 2 || got[0] != "in-cluster" || got[1] != "dev" {
		t.Errorf("clusters = %v: the cluster of the hub comes first, with no object of its own", got)
	}
	_, out = call(t, srv, "GET", "/api/v1/clusters", "zed", "")
	if got := names(out); len(got) != 0 {
		t.Errorf("a stranger sees clusters: %v", got)
	}
}

func TestConfigAndUI(t *testing.T) {
	srv, _ := setup(t)

	code, out := call(t, srv, "GET", "/api/v1/config", "", "")
	if code != 200 || out["issuer"] != "https://idp.example.com" || out["clientId"] != "proacd" {
		t.Errorf("config: %d %v", code, out)
	}

	get := func(path string) (int, string, http.Header) {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header
	}
	for _, path := range []string{"/", "/applications/default/web", "/assets/app.js"} {
		code, body, h := get(path)
		if code != 200 || (path != "/assets/app.js" && !strings.Contains(body, "ui")) || h.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: %d %q %v", path, code, body, h)
		}
	}
	if code, body, _ := get("/assets/app.js"); body != "js" {
		t.Errorf("asset: %d %q", code, body)
	}
	if code, _, h := get("/api/v1/me"); code != 401 || h.Get("Cache-Control") != "no-store" {
		t.Errorf("the API stays protected next to the UI: %d %v", code, h)
	}
	if code, _, _ := get("/api/v1/nothing"); code != 401 {
		t.Errorf("unknown API paths are not served by the UI: %d", code)
	}
}

func TestListProjectsHidesRolesFromNonAdmins(t *testing.T) {
	srv, _ := setup(t)
	_, out := call(t, srv, "GET", "/api/v1/projects", "ana", "")
	items := out["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items = %v", items)
	}
	spec := items[0].(map[string]any)["spec"].(map[string]any)
	if spec["roles"] != nil {
		t.Errorf("a developer must not see the roles: %v", spec["roles"])
	}
	if spec["display"] == nil {
		t.Errorf("the display is for everyone: %v", spec)
	}
	_, out = call(t, srv, "GET", "/api/v1/projects", "admin", "")
	spec = out["items"].([]any)[0].(map[string]any)["spec"].(map[string]any)
	if roles, _ := spec["roles"].([]any); len(roles) != 3 {
		t.Errorf("an admin sees the roles: %v", spec["roles"])
	}
}

func TestPromoteNowAndPause(t *testing.T) {
	ctx := context.Background()
	stagePath := "/api/v1/namespaces/proj-shop/pipelines/shop/stages/prod/promote"
	pausePath := "/api/v1/namespaces/proj-shop/pipelines/shop/pause"
	key := types.NamespacedName{Namespace: ns, Name: "shop"}

	// prepare gives the pipeline a wait on prod, with a change waiting for its time, and two promoters:
	// lia for prod only, ana for the whole project.
	prepare := func(t *testing.T, mutate func(*gitopsv1alpha1.Pipeline)) (*httptest.Server, client.Client) {
		srv, c := setup(t)
		var proj gitopsv1alpha1.Project
		if err := c.Get(ctx, types.NamespacedName{Namespace: hubNS, Name: "shop"}, &proj); err != nil {
			t.Fatal(err)
		}
		proj.Spec.Roles = append(proj.Spec.Roles,
			gitopsv1alpha1.ProjectRole{Name: "prod-promoter", Groups: []string{"release"}, Permissions: []string{"promote"}, Environments: []string{"prod"}},
			gitopsv1alpha1.ProjectRole{Name: "promoter", Groups: []string{"devs"}, Permissions: []string{"promote"}},
		)
		if err := c.Update(ctx, &proj); err != nil {
			t.Fatal(err)
		}
		var p gitopsv1alpha1.Pipeline
		if err := c.Get(ctx, key, &p); err != nil {
			t.Fatal(err)
		}
		p.Spec.Stages[1].PromoteAfter = &metav1.Duration{Duration: 72 * time.Hour}
		p.Status.Stages = []gitopsv1alpha1.StageStatus{{Name: "prod", Proposal: "abc123", Phase: controller.PhaseScheduled}}
		if mutate != nil {
			mutate(&p)
		}
		if err := c.Update(ctx, &p); err != nil {
			t.Fatal(err)
		}
		return srv, c
	}
	get := func(c client.Client) gitopsv1alpha1.Pipeline {
		var p gitopsv1alpha1.Pipeline
		if err := c.Get(ctx, key, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("a promoter skips the wait for that exact change", func(t *testing.T) {
		srv, c := prepare(t, nil)
		if code, _ := call(t, srv, "POST", stagePath, "lia", `{"proposal":"abc123"}`); code != 202 {
			t.Fatalf("status = %d", code)
		}
		if got := get(c).Annotations[controller.PromoteNowAnnotationPrefix+"prod"]; got != "abc123" {
			t.Errorf("annotation = %q", got)
		}
	})
	for _, tt := range []struct {
		name, token, body string
		code              int
		mutate            func(*gitopsv1alpha1.Pipeline)
	}{
		{"someone without promote cannot", "eva", `{"proposal":"abc123"}`, 403, nil},
		{"another change", "lia", `{"proposal":"other"}`, 409, nil},
		{"no proposal", "lia", `{}`, 400, nil},
		{"a stage that is not waiting", "lia", `{"proposal":"abc123"}`, 409, func(p *gitopsv1alpha1.Pipeline) { p.Status.Stages[0].Phase = controller.PhaseHealthy }},
		{"a stage without a wait", "lia", `{"proposal":"abc123"}`, 409, func(p *gitopsv1alpha1.Pipeline) { p.Spec.Stages[1].PromoteAfter = nil }},
		{"a paused pipeline", "lia", `{"proposal":"abc123"}`, 409, func(p *gitopsv1alpha1.Pipeline) { p.Spec.Paused = true }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, c := prepare(t, tt.mutate)
			if code, _ := call(t, srv, "POST", stagePath, tt.token, tt.body); code != tt.code {
				t.Fatalf("status = %d, want %d", code, tt.code)
			}
			if got := get(c).Annotations[controller.PromoteNowAnnotationPrefix+"prod"]; got != "" {
				t.Errorf("annotation = %q, want none", got)
			}
		})
	}

	t.Run("a promoter of the whole project pauses and resumes", func(t *testing.T) {
		srv, c := prepare(t, nil)
		if code, _ := call(t, srv, "POST", pausePath, "ana", `{"paused":true}`); code != 200 || !get(c).Spec.Paused {
			t.Fatalf("pause: status = %d, paused = %v", code, get(c).Spec.Paused)
		}
		if code, _ := call(t, srv, "POST", pausePath, "ana", `{"paused":false}`); code != 200 || get(c).Spec.Paused {
			t.Fatalf("resume: status = %d, paused = %v", code, get(c).Spec.Paused)
		}
	})
	t.Run("a promoter of one environment cannot freeze the whole pipeline", func(t *testing.T) {
		srv, c := prepare(t, nil)
		if code, _ := call(t, srv, "POST", pausePath, "lia", `{"paused":true}`); code != 403 || get(c).Spec.Paused {
			t.Errorf("status = %d, paused = %v", code, get(c).Spec.Paused)
		}
	})
	t.Run("a bad body", func(t *testing.T) {
		srv, _ := prepare(t, nil)
		if code, _ := call(t, srv, "POST", pausePath, "ana", `{"stop":true}`); code != 400 {
			t.Errorf("status = %d", code)
		}
	})
}

func TestRollback(t *testing.T) {
	ctx := context.Background()
	path := func(app string) string { return "/api/v1/namespaces/proj-shop/applications/" + app + "/rollback" }
	key := types.NamespacedName{Namespace: ns, Name: "web-dev"}

	// prepare gives web-dev a history of two syncs, the second being where it is now.
	prepare := func(t *testing.T, mutate func(*gitopsv1alpha1.Application)) (*httptest.Server, client.Client) {
		srv, c := setup(t)
		var app gitopsv1alpha1.Application
		if err := c.Get(ctx, key, &app); err != nil {
			t.Fatal(err)
		}
		app.Status.Revision = "sha-2"
		app.Status.History = []gitopsv1alpha1.SyncRecord{
			{ID: 1, Revision: "sha-1", Trigger: "Automated", SyncedAt: metav1.Now()},
			{ID: 2, Revision: "sha-2", Trigger: "Manual", By: "ana@example.com", SyncedAt: metav1.Now()},
		}
		if mutate != nil {
			mutate(&app)
		}
		if err := c.Update(ctx, &app); err != nil {
			t.Fatal(err)
		}
		return srv, c
	}
	get := func(t *testing.T, c client.Client) gitopsv1alpha1.Application {
		var app gitopsv1alpha1.Application
		if err := c.Get(ctx, key, &app); err != nil {
			t.Fatal(err)
		}
		return app
	}
	auto := func(a *gitopsv1alpha1.Application) {
		a.Spec.SyncPolicy = &gitopsv1alpha1.SyncPolicy{Automated: &gitopsv1alpha1.AutomatedSync{SelfHeal: true}}
	}

	t.Run("who may sync asks for an earlier revision of their application", func(t *testing.T) {
		srv, c := prepare(t, nil)
		code, out := call(t, srv, "POST", path("web-dev"), "ana", `{"id":1}`)
		if code != http.StatusAccepted || out["revision"] != "sha-1" {
			t.Fatalf("status = %d, %v", code, out)
		}
		app := get(t, c)
		if app.Annotations[controller.AnnotationRollback] != "sha-1" || app.Annotations[controller.AnnotationSync] != "ana@example.com" {
			t.Errorf("annotations = %v", app.Annotations)
		}
	})

	t.Run("those who may not sync it cannot", func(t *testing.T) {
		srv, c := prepare(t, nil)
		for name, tc := range map[string]struct{ user, app string }{"a viewer": {"eva", "web-dev"}, "a developer of another environment": {"ana", "web-prod"}, "a stranger": {"zed", "web-dev"}} {
			if code, _ := call(t, srv, "POST", path(tc.app), tc.user, `{"id":1}`); code != http.StatusForbidden && code != http.StatusNotFound {
				t.Errorf("%s: status = %d", name, code)
			}
		}
		if _, ok := get(t, c).Annotations[controller.AnnotationRollback]; ok {
			t.Error("a refused request left an annotation")
		}
	})

	t.Run("it needs a sync of the history that is not where the application is", func(t *testing.T) {
		srv, _ := prepare(t, nil)
		for name, body := range map[string]string{"no id": `{}`, "an id that does not exist": `{"id":9}`, "the current revision": `{"id":2}`, "an unknown field": `{"id":1,"revision":"x"}`} {
			if code, _ := call(t, srv, "POST", path("web-dev"), "ana", body); code != http.StatusBadRequest {
				t.Errorf("%s: status = %d", name, code)
			}
		}
	})

	t.Run("software the hub carries cannot be rolled back", func(t *testing.T) {
		srv, _ := prepare(t, func(a *gitopsv1alpha1.Application) { a.Spec.Source.Builtin = "external-secrets" })
		if code, _ := call(t, srv, "POST", path("web-dev"), "admin", `{"id":1}`); code != http.StatusBadRequest {
			t.Errorf("status = %d", code)
		}
	})

	t.Run("automatic sync has to be paused, which keeps the policy", func(t *testing.T) {
		srv, c := prepare(t, auto)
		if code, _ := call(t, srv, "POST", path("web-dev"), "ana", `{"id":1}`); code != http.StatusConflict {
			t.Errorf("without pausing: status = %d", code)
		}
		if get(t, c).Spec.Paused {
			t.Fatal("a refused request paused the application")
		}
		if code, out := call(t, srv, "POST", path("web-dev"), "ana", `{"id":1,"pauseAutoSync":true}`); code != http.StatusAccepted {
			t.Fatalf("status = %d, %v", code, out)
		}
		app := get(t, c)
		if !app.Spec.Paused || app.Spec.SyncPolicy.Automated == nil || app.Annotations[controller.AnnotationRollback] != "sha-1" {
			t.Errorf("spec = %+v, annotations = %v", app.Spec, app.Annotations)
		}
	})
}

func TestPauseApplication(t *testing.T) {
	srv, c := setup(t)
	path := func(app string) string { return "/api/v1/namespaces/proj-shop/applications/" + app + "/pause" }
	paused := func() bool {
		var app gitopsv1alpha1.Application
		if err := c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: "web-dev"}, &app); err != nil {
			t.Fatal(err)
		}
		return app.Spec.Paused
	}
	for name, tc := range map[string]struct{ user, app string }{"a viewer": {"eva", "web-dev"}, "a developer of another environment": {"ana", "web-prod"}} {
		if code, _ := call(t, srv, "POST", path(tc.app), tc.user, `{"paused":true}`); code != http.StatusForbidden {
			t.Errorf("%s: status = %d", name, code)
		}
	}
	for _, want := range []bool{true, false} {
		if code, out := call(t, srv, "POST", path("web-dev"), "ana", fmt.Sprintf(`{"paused":%t}`, want)); code != http.StatusOK || paused() != want {
			t.Errorf("paused=%t: status = %d, %v", want, code, out)
		}
	}
}
