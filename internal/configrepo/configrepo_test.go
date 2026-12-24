package configrepo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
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

// The folder holds values and the version only: the templates stay with the application.
func TestWrite(t *testing.T) {
	root := t.TempDir()
	sha := strings.Repeat("b", 40)
	app := App{Name: "api", Values: map[string]any{"image": map[string]any{"repository": "nginx"}}, Tag: "1.4.2", Templates: sha,
		Environments: map[string]string{"dev": "", "prod": "replicas: 4"}}
	if err := Write(root, "shop", app); err != nil {
		t.Fatal(err)
	}
	if err := Write(root, "shop", app); err == nil {
		t.Fatal("an existing application must not be overwritten")
	}
	read := func(name string) map[string]any {
		data, err := os.ReadFile(filepath.Join(root, AppDir("shop", "api"), name))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]any{}
		if err := yaml.Unmarshal(data, &out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return out
	}
	if len(read("dev/"+ValuesFile)) != 0 || read("prod/" + ValuesFile)["replicas"] != float64(4) {
		t.Error("each environment keeps its own values")
	}
	release := read("prod/" + ReleaseFile)
	if release["image"].(map[string]any)["tag"] != "1.4.2" || release["templates"].(map[string]any)["revision"] != sha {
		t.Errorf("release = %v", release)
	}
	if read(ValuesFile)["image"].(map[string]any)["repository"] != "nginx" {
		t.Error("the image is common to every environment")
	}
}

func TestReleaseOf(t *testing.T) {
	if app, ok := ReleaseOf("shop", "/projects/shop/apps/api/dev/release.yaml"); !ok || app != "projects/shop/apps/api" {
		t.Errorf("%q %v", app, ok)
	}
	for _, bad := range []string{"projects/other/apps/api/dev/release.yaml", "projects/shop/apps/api/dev/values.yaml",
		"projects/shop/apps/api/release.yaml", "envs/dev", "projects/shop/apps/api/dev/x/release.yaml"} {
		if _, ok := ReleaseOf("shop", bad); ok {
			t.Errorf("%q is not the release of an environment", bad)
		}
	}
}
