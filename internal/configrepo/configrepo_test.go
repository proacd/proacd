package configrepo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/render"
)

func TestPrepare(t *testing.T) {
	for name, tc := range map[string]struct {
		files []string
		want  error
	}{
		"empty":            {},
		"new on a host":    {files: []string{"README.md", "LICENSE", ".gitignore"}},
		"already prepared": {files: []string{Marker, "projects"}},
		"of somebody else": {files: []string{"README.md", "main.go"}, want: ErrNotEmpty},
	} {
		dir := t.TempDir()
		for _, f := range tc.files {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := Prepare(dir); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(dir, Marker)); (err == nil) != (tc.want == nil) {
			t.Errorf("%s: marker: %v", name, err)
		}
	}
}

func TestCheckPath(t *testing.T) {
	repo := &gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{Annotation: "true"}}}
	for p, ok := range map[string]bool{
		"projects/shop/apps/api": true, "/projects/shop/apps/api/dev": true,
		".": false, "": false, "projects": false, "projects/shop": false, "projects/shopping/apps/api": false,
		"projects/shop/../payments/apps/api": false,
	} {
		if err := CheckPath(repo, "shop", p); (err == nil) != ok {
			t.Errorf("%q: %v", p, err)
		}
	}
	if err := CheckPath(&gitopsv1alpha1.Repository{}, "shop", "."); err != nil {
		t.Errorf("another repository: %v", err)
	}
}

func TestAppOf(t *testing.T) {
	for p, want := range map[string]string{
		"projects/shop/apps/api/dev/release.yaml": "projects/shop/apps/api", "/projects/shop/apps/api": "projects/shop/apps/api",
		"projects/shop": "", "envs/dev": "", "projects/shop/apps/api/../web/release.yaml": "projects/shop/apps/web",
	} {
		if got := AppOf(p); got != want {
			t.Errorf("%q: %q", p, got)
		}
	}
}

// What is written has to render: this is what the controller does with it.
func TestWrittenApplicationRenders(t *testing.T) {
	root := t.TempDir()
	app := App{Name: "api", Image: "ghcr.io/acme/api", Tag: "1.4.2", Port: 8080, Env: map[string]string{"MODE": "on"},
		Environments: []Environment{{Name: "dev", Replicas: 1}, {Name: "prod", Replicas: 4, Domain: "api.acme.com"}}}
	if err := Write(root, "shop", app); err != nil {
		t.Fatal(err)
	}
	if err := Write(root, "shop", app); err == nil {
		t.Fatal("an existing application must not be overwritten")
	}
	for env, want := range map[string]int{"dev": 2, "prod": 3} {
		objs, err := render.Render(context.Background(), filepath.Join(root, AppDir("shop", "api")), render.Options{
			Type: render.TypeHelm, Namespace: "shop", Helm: render.HelmOptions{ReleaseName: "api", ValueFiles: []string{env + "/" + ValuesFile, env + "/" + ReleaseFile}},
		})
		if err != nil || len(objs) != want {
			t.Fatalf("%s: %d objects, %v", env, len(objs), err)
		}
		for _, o := range objs {
			if o.GetKind() != "Deployment" {
				continue
			}
			out, _ := yaml.Marshal(o.Object)
			for _, s := range []string{"image: ghcr.io/acme/api:1.4.2", "containerPort: 8080", "name: MODE", `value: "on"`} {
				if !strings.Contains(string(out), s) {
					t.Errorf("%s: missing %q in\n%s", env, s, out)
				}
			}
		}
	}
}
