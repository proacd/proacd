package api

import (
	"context"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/git"
)

// localGit reaches a bare repository on disk, whatever the address of the Repository says.
type localGit struct {
	git.Client
	path string
	// code is the repository of the application, reached by its own address.
	code string
}

const codeURL = "https://git.example.com/acme/api.git"

func (l *localGit) at(o git.Options) git.Options {
	if o.URL == codeURL {
		return git.Options{URL: l.code}
	}
	return git.Options{URL: l.path}
}

// push commits files to the repository of the application and returns the commit.
func (l *localGit) push(t *testing.T, files map[string]string) string {
	t.Helper()
	sha, err := l.Client.CommitAndPush(context.Background(), git.Options{URL: l.code}, git.CommitOptions{BaseBranch: "main", Message: "change", InitEmpty: true}, func(dir string) error {
		for name, content := range files {
			full := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return sha
}

func (l *localGit) Fetch(ctx context.Context, o git.Options, revision, dest string) (string, error) {
	return l.Client.Fetch(ctx, l.at(o), revision, dest)
}

func (l *localGit) CommitAndPush(ctx context.Context, o git.Options, co git.CommitOptions, edit func(string) error) (string, error) {
	return l.Client.CommitAndPush(ctx, l.at(o), co, edit)
}

func (l *localGit) read(t *testing.T, name string) string {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "out")
	if _, err := l.Client.Fetch(context.Background(), git.Options{URL: l.path}, "main", dest); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dest, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func configHub(t *testing.T) (*hub, *localGit) {
	t.Helper()
	h := newHub(t)
	remote := &localGit{path: t.TempDir()}
	if _, err := gogit.PlainInit(remote.path, true); err != nil {
		t.Fatal(err)
	}
	remote.code = t.TempDir()
	repo, err := gogit.PlainInit(remote.code, true)
	if err != nil {
		t.Fatal(err)
	}
	// A bare repository starts at master: the branch written here is main.
	if err := repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName("main"))); err != nil {
		t.Fatal(err)
	}
	remote.push(t, map[string]string{
		"proacd/values.yaml": "replicas: 1\n",
		"proacd/cm.yaml":     "{{- if .Values.broken }}{{ fail \"broken on purpose\" }}{{ end }}\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}\ndata:\n  image: \"{{ .Values.image.repository }}:{{ .Values.image.tag }}\"\n  replicas: \"{{ int .Values.replicas }}\"\n",
	})
	h.s.Git = remote
	var project gitopsv1alpha1.Project
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "shop"}, &project); err != nil {
		t.Fatal(err)
	}
	project.Spec.SourceRepositories = append(project.Spec.SourceRepositories, "code")
	project.Spec.AllowedImages = []string{"ghcr.io/acme/*"}
	project.Spec.Destinations = []gitopsv1alpha1.ProjectDestination{{Cluster: "dev", Namespace: "*"}}
	if err := h.c.Update(t.Context(), &project); err != nil {
		t.Fatal(err)
	}
	code := &gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Name: "code", Namespace: hubNS}, Spec: gitopsv1alpha1.RepositorySpec{URL: codeURL}}
	if err := h.c.Create(t.Context(), code); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dev", "stg"} {
		env := &gitopsv1alpha1.Environment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: shopNS}, Spec: gitopsv1alpha1.EnvironmentSpec{Project: "shop", Cluster: "dev", Namespace: "shop-" + name}}
		if err := h.c.Create(t.Context(), env); err != nil {
			t.Fatal(err)
		}
	}
	return h, remote
}

const configPath = "/api/v1/config-repository"

func newAPI(envs ...string) map[string]any {
	list := make([]map[string]any, 0, len(envs))
	for _, e := range envs {
		list = append(list, map[string]any{"environment": e, "values": "replicas: 2\n"})
	}
	return map[string]any{"name": "api", "project": "shop", "source": map[string]any{"repository": "code"}, "image": "ghcr.io/acme/api", "tag": "1.4.2",
		"environments": list, "automated": true, "follow": true}
}

func TestConfigurationRepository(t *testing.T) {
	h, remote := configHub(t)
	admin, owner, dev := h.as(t, "admin"), h.as(t, "pam"), h.as(t, "dana")

	connect := map[string]any{"url": "https://git.example.com/acme/config.git", "credentials": map[string]any{"token": "glpat-secret"}}
	if code, _ := h.do(t, "POST", configPath, owner, connect); code != http.StatusForbidden {
		t.Fatalf("connecting is for administrators of the hub: %d", code)
	}
	if code, out := h.do(t, "POST", configPath+"/applications", owner, newAPI("dev")); code != http.StatusConflict {
		t.Fatalf("without a repository: %d %v", code, out)
	}
	if code, out := h.do(t, "POST", configPath, admin, connect); code != http.StatusCreated {
		t.Fatalf("connect: %d %v", code, out)
	}
	if !strings.Contains(remote.read(t, "proacd.yaml"), "layout: 1") {
		t.Fatal("the layout was not written")
	}
	if code, _ := h.do(t, "POST", configPath, admin, connect); code != http.StatusConflict {
		t.Fatalf("a second repository: %d", code)
	}
	if _, out := h.do(t, "GET", configPath, dev, nil); out["connected"] != true || out["url"] != nil {
		t.Fatalf("the address is for administrators: %v", out)
	}

	if code, _ := h.do(t, "POST", configPath+"/applications", dev, newAPI("dev")); code != http.StatusForbidden {
		t.Fatalf("a developer creates nothing: %d", code)
	}
	if code, out := h.do(t, "POST", configPath+"/applications", owner, newAPI("dev", "stg")); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	var app gitopsv1alpha1.Application
	if err := h.c.Get(t.Context(), client.ObjectKey{Namespace: shopNS, Name: "api-stg"}, &app); err != nil {
		t.Fatal(err)
	}
	if app.Spec.Source.Path != "proacd" || app.Spec.Source.Repository != "code" || app.Spec.Source.Values == nil || app.Spec.Source.Values.Path != "projects/shop/apps/api" || app.Spec.Destination.Namespace != "shop-stg" || app.Spec.SyncPolicy.Automated == nil {
		t.Fatalf("spec = %+v", app.Spec)
	}
	if got := remote.read(t, "projects/shop/apps/api/dev/release.yaml"); !strings.Contains(got, "tag: 1.4.2") {
		t.Fatalf("release = %q", got)
	}
	if got := remote.read(t, "projects/shop/apps/api/stg/release.yaml"); !strings.Contains(got, "revision: ") {
		t.Fatalf("the version says the commit of the templates: %q", got)
	}
	var pipeline gitopsv1alpha1.Pipeline
	if err := h.c.Get(t.Context(), client.ObjectKey{Namespace: shopNS, Name: "api"}, &pipeline); err != nil {
		t.Fatal(err)
	}
	stages := pipeline.Spec.Stages
	if len(stages) != 2 || stages[0].Approval != nil || stages[1].Approval == nil || stages[1].Path != "projects/shop/apps/api/stg/release.yaml" {
		t.Fatalf("stages = %+v", stages)
	}
	if pipeline.Spec.Templates == nil || pipeline.Spec.Templates.Path != "proacd" || len(pipeline.Spec.Images) != 1 || pipeline.Spec.Images[0].Policy.Semver == "" {
		t.Fatalf("a new commit and a new image reach the first environment: %+v", pipeline.Spec)
	}
	if code, _ := h.do(t, "POST", configPath+"/applications", owner, newAPI("dev")); code != http.StatusBadRequest {
		t.Fatalf("the same application twice: %d", code)
	}
	refusedApplications(t, h, owner)
}

// refusedApplications are the requests that must change nothing.
func refusedApplications(t *testing.T, h *hub, owner string) {
	t.Helper()
	for name, change := range map[string]map[string]any{
		"no folder":             {"source": map[string]any{"repository": "code", "path": "nothing"}},
		"a repository unknown":  {"source": map[string]any{"repository": "other"}},
		"an image not allowed":  {"image": "nginx"},
		"values that break":     {"values": "broken: true\n", "environments": []map[string]any{{"environment": "dev"}}},
		"the configuration one": {"source": map[string]any{"repository": "proacd-config"}},
	} {
		body := newAPI("dev")
		body["name"] = "web"
		maps.Copy(body, change)
		if code, out := h.do(t, "POST", configPath+"/applications", owner, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
}

func TestProjectsKeepToTheirFolder(t *testing.T) {
	h, _ := configHub(t)
	admin, owner := h.as(t, "admin"), h.as(t, "pam")
	h.do(t, "POST", configPath, admin, map[string]any{"url": "https://git.example.com/acme/config.git"})
	for path, ok := range map[string]bool{"projects/shop/apps/x": true, ".": false, "projects/secret/apps/x": false, "projects/shop/../secret": false} {
		body := map[string]any{"name": "x", "spec": map[string]any{"project": "shop", "environment": "dev",
			"source": map[string]any{"repository": "proacd-config", "path": path}}}
		code, out := h.do(t, "POST", "/api/v1/namespaces/"+shopNS+"/applications", owner, body)
		if ok != (code == http.StatusCreated) {
			t.Errorf("%s: %d %v", path, code, out)
		}
		if code == http.StatusCreated {
			h.do(t, "DELETE", "/api/v1/namespaces/"+shopNS+"/applications/x", owner, nil)
		}
	}
}

func TestEditingValues(t *testing.T) {
	h, remote := configHub(t)
	admin, owner, dev := h.as(t, "admin"), h.as(t, "pam"), h.as(t, "dana")
	h.do(t, "POST", configPath, admin, map[string]any{"url": "https://git.example.com/acme/config.git"})
	if code, out := h.do(t, "POST", configPath+"/applications", owner, newAPI("dev")); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	path := "/api/v1/namespaces/" + shopNS + "/applications/api-dev/values"
	if code, _ := h.do(t, "GET", path, dev, nil); code != http.StatusForbidden {
		t.Fatalf("a developer: %d", code)
	}
	code, v := h.do(t, "GET", path, owner, nil)
	if code != http.StatusOK || !strings.Contains(v["environment"].(string), "replicas: 2") {
		t.Fatalf("read: %d %v", code, v)
	}
	with := func(environment string) map[string]any {
		return map[string]any{"common": v["common"], "environment": environment, "release": v["release"], "revision": v["revision"]}
	}
	for name, bad := range map[string]string{"not YAML": "a: [", "does not render": "broken: true\n"} {
		if code, out := h.do(t, "PUT", path, owner, with(bad)); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if code, out := h.do(t, "PUT", path, owner, with("replicas: 5\n")); code != http.StatusOK {
		t.Fatalf("save: %d %v", code, out)
	}
	if got := remote.read(t, "projects/shop/apps/api/dev/values.yaml"); got != "replicas: 5\n" {
		t.Fatalf("file = %q", got)
	}
	if code, out := h.do(t, "PUT", path, owner, with("replicas: 9\n")); code != http.StatusConflict {
		t.Fatalf("an edit of an old text: %d %v", code, out)
	}
	if code, _ := h.do(t, "GET", "/api/v1/namespaces/"+shopNS+"/applications/web/values", owner, nil); code != http.StatusConflict {
		t.Fatalf("an application of another repository: %d", code)
	}
}

func TestPipelineChanges(t *testing.T) {
	h, remote := configHub(t)
	admin, owner := h.as(t, "admin"), h.as(t, "pam")
	h.do(t, "POST", configPath, admin, map[string]any{"url": "https://git.example.com/acme/config.git"})
	if code, out := h.do(t, "POST", configPath+"/applications", owner, newAPI("dev", "stg")); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	changes := "/api/v1/namespaces/" + shopNS + "/pipelines/api/stages/stg/changes"
	if code, out := h.do(t, "GET", changes, owner, nil); code != http.StatusOK || len(out["files"].([]any)) != 0 {
		t.Fatalf("nothing to promote: %d %v", code, out)
	}

	sha := remote.push(t, map[string]string{"proacd/extra.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: extra\n"})
	values := "/api/v1/namespaces/" + shopNS + "/applications/api-dev/values"
	_, v := h.do(t, "GET", values, owner, nil)
	v["release"] = "image:\n  tag: 1.5.0\ntemplates:\n  revision: " + sha + "\n"
	if code, out := h.do(t, "PUT", values, owner, v); code != http.StatusOK {
		t.Fatalf("save: %d %v", code, out)
	}

	code, out := h.do(t, "GET", changes, owner, nil)
	if code != http.StatusOK {
		t.Fatalf("changes: %d %v", code, out)
	}
	current, next := out["current"].(map[string]any), out["next"].(map[string]any)
	files := out["files"].([]any)
	if current["image"] != "1.4.2" || next["image"] != "1.5.0" || out["from"] != "dev" || out["proposal"] == "" || len(files) != 2 ||
		files[1].(map[string]any)["path"] != "extra.yaml" || files[1].(map[string]any)["before"] != "" {
		t.Fatalf("changes = %v", out)
	}
	if code, _ := h.do(t, "GET", "/api/v1/namespaces/"+shopNS+"/pipelines/api/stages/dev/changes", owner, nil); code != http.StatusNotFound {
		t.Fatalf("the first stage: %d", code)
	}
}

func TestAddingAnEnvironment(t *testing.T) {
	h, remote := configHub(t)
	admin, owner, dev := h.as(t, "admin"), h.as(t, "pam"), h.as(t, "dana")
	h.do(t, "POST", configPath, admin, map[string]any{"url": "https://git.example.com/acme/config.git"})
	if code, out := h.do(t, "POST", configPath+"/applications", owner, newAPI("dev")); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	path := "/api/v1/namespaces/" + shopNS + "/applications/api-dev/environments"
	stg := map[string]any{"environment": "stg", "after": "dev", "values": "replicas: 3"}
	if code, _ := h.do(t, "POST", path, dev, stg); code != http.StatusForbidden {
		t.Fatalf("a developer: %d", code)
	}
	for name, bad := range map[string]map[string]any{
		"the one it is in":  {"environment": "dev"},
		"an unknown one":    {"environment": "nowhere"},
		"an unknown stage":  {"environment": "stg", "after": "qa"},
		"values that break": {"environment": "stg", "after": "dev", "values": "broken: true\n"},
	} {
		if code, out := h.do(t, "POST", path, owner, bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if code, out := h.do(t, "POST", path, owner, stg); code != http.StatusCreated {
		t.Fatalf("add: %d %v", code, out)
	}
	var app gitopsv1alpha1.Application
	if err := h.c.Get(t.Context(), client.ObjectKey{Namespace: shopNS, Name: "api-stg"}, &app); err != nil {
		t.Fatal(err)
	}
	if app.Spec.Environment != "stg" || app.Spec.Destination.Namespace != "shop-stg" || app.Spec.Source.Values.Files[2] != "stg/release.yaml" {
		t.Fatalf("spec = %+v", app.Spec)
	}
	if got := remote.read(t, "projects/shop/apps/api/stg/release.yaml"); got != remote.read(t, "projects/shop/apps/api/dev/release.yaml") {
		t.Fatalf("it starts with the version of dev: %q", got)
	}
	if got := remote.read(t, "projects/shop/apps/api/stg/values.yaml"); got != "replicas: 3\n" {
		t.Fatalf("values = %q", got)
	}
	var pipeline gitopsv1alpha1.Pipeline
	if err := h.c.Get(t.Context(), client.ObjectKey{Namespace: shopNS, Name: "api"}, &pipeline); err != nil {
		t.Fatal(err)
	}
	stages := pipeline.Spec.Stages
	if len(stages) != 2 || stages[1].Name != "stg" || stages[1].Approval == nil || !stages[1].Approval.Required {
		t.Fatalf("stages = %+v", stages)
	}
	if code, _ := h.do(t, "POST", path, owner, stg); code != http.StatusBadRequest {
		t.Fatalf("twice: %d", code)
	}
}
