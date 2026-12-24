package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gogit "github.com/go-git/go-git/v5"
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
}

func (l *localGit) Fetch(ctx context.Context, _ git.Options, revision, dest string) (string, error) {
	return l.Client.Fetch(ctx, git.Options{URL: l.path}, revision, dest)
}

func (l *localGit) CommitAndPush(ctx context.Context, _ git.Options, co git.CommitOptions, edit func(string) error) (string, error) {
	return l.Client.CommitAndPush(ctx, git.Options{URL: l.path}, co, edit)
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
	h.s.Git = remote
	var project gitopsv1alpha1.Project
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "shop"}, &project); err != nil {
		t.Fatal(err)
	}
	project.Spec.Destinations = []gitopsv1alpha1.ProjectDestination{{Cluster: "dev", Namespace: "*"}}
	if err := h.c.Update(t.Context(), &project); err != nil {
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
		list = append(list, map[string]any{"environment": e, "replicas": 2})
	}
	return map[string]any{"name": "api", "project": "shop", "image": "ghcr.io/acme/api", "tag": "1.4.2", "port": 8080, "environments": list, "automated": true}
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
	if app.Spec.Source.Path != "projects/shop/apps/api" || app.Spec.Source.Repository != "proacd-config" || app.Spec.Destination.Namespace != "shop-stg" || app.Spec.SyncPolicy.Automated == nil {
		t.Fatalf("spec = %+v", app.Spec)
	}
	if got := remote.read(t, "projects/shop/apps/api/dev/release.yaml"); !strings.Contains(got, "tag: 1.4.2") {
		t.Fatalf("release = %q", got)
	}
	if code, _ := h.do(t, "POST", configPath+"/applications", owner, newAPI("dev")); code != http.StatusBadRequest {
		t.Fatalf("the same application twice: %d", code)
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
	for name, bad := range map[string]string{"not YAML": "a: [", "does not render": "ingress: 3\ndomain: a.example.com\n"} {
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
