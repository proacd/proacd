package render

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, dir string, opts Options) []string {
	t.Helper()
	objs, err := Render(context.Background(), dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(objs))
	for _, o := range objs {
		out = append(out, o.GetKind()+"/"+o.GetName())
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDetect(t *testing.T) {
	dir := t.TempDir()
	if got := Detect(dir); got != TypeDirectory {
		t.Errorf("empty dir = %s", got)
	}
	write(t, dir, "Chart.yaml", "name: x\nversion: 0.1.0\n")
	if got := Detect(dir); got != TypeHelm {
		t.Errorf("chart = %s", got)
	}
	write(t, dir, "kustomization.yaml", "resources: []\n")
	if got := Detect(dir); got != TypeKustomize {
		t.Errorf("kustomization wins over chart, got %s", got)
	}
}

func TestDirectory(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: b\n---\n---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n")
	write(t, dir, "sub/svc.yml", "apiVersion: v1\nkind: Service\nmetadata:\n  name: web\n")
	write(t, dir, "sub/list.json", `{"apiVersion":"v1","kind":"List","items":[{"apiVersion":"v1","kind":"Secret","metadata":{"name":"s"}}]}`)
	write(t, dir, "README.md", "ignored")
	write(t, dir, ".git/config.yaml", "kind: Ignored")

	got := names(t, dir, Options{})
	want := []string{"ConfigMap/a", "ConfigMap/b", "Secret/s", "Service/web"}
	if !equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDirectoryInvalidYAML(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "bad.yaml", "kind: [unclosed")
	if _, err := Render(context.Background(), dir, Options{}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestKustomize(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "kustomization.yaml", "namePrefix: dev-\nresources:\n  - cm.yaml\n")
	write(t, dir, "cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: app\n")

	got := names(t, dir, Options{})
	if want := []string{"ConfigMap/dev-app"}; !equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestHelm(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Chart.yaml", "apiVersion: v2\nname: demo\nversion: 0.1.0\n")
	write(t, dir, "values.yaml", "replicas: 1\n")
	write(t, dir, "values-prod.yaml", "replicas: 5\n")
	write(t, dir, "templates/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-cfg\n  namespace: {{ .Release.Namespace }}\ndata:\n  replicas: \"{{ .Values.replicas }}\"\n")

	objs, err := Render(context.Background(), dir, Options{
		Namespace: "shop",
		Helm:      HelmOptions{ReleaseName: "api", ValueFiles: []string{"values-prod.yaml"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 1 {
		t.Fatalf("got %d objects", len(objs))
	}
	o := objs[0]
	if o.GetName() != "api-cfg" || o.GetNamespace() != "shop" {
		t.Errorf("name/namespace = %s/%s", o.GetName(), o.GetNamespace())
	}
	data, _ := nestedString(o.Object, "data", "replicas")
	if data != "5" {
		t.Errorf("replicas = %q, want 5 (from values-prod.yaml)", data)
	}
}

func TestHelmValueFileCannotEscape(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Chart.yaml", "apiVersion: v2\nname: demo\nversion: 0.1.0\n")
	write(t, dir, "templates/cm.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n")
	outside := filepath.Join(filepath.Dir(dir), "outside-values.yaml")
	if err := os.WriteFile(outside, []byte("a: b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(outside) }()

	_, err := Render(context.Background(), dir, Options{Helm: HelmOptions{ValueFiles: []string{"../outside-values.yaml"}}})
	if err == nil {
		t.Fatal("a values file outside the chart directory must not be read")
	}
}

func nestedString(obj map[string]any, path ...string) (string, bool) {
	var cur any = obj
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return "", false
		}
		cur = m[p]
	}
	s, ok := cur.(string)
	return s, ok
}

func TestHelmAsksTheClusterForItsVersionAndAPIs(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "Chart.yaml", "apiVersion: v2\nname: caps\nversion: 0.1.0\nkubeVersion: \">=1.30.0-0\"\n")
	write(t, dir, "templates/cm.yaml", `apiVersion: v1
kind: ConfigMap
metadata:
  name: caps
data:
  kube: "{{ .Capabilities.KubeVersion.Version }}"
  hasExample: "{{ .Capabilities.APIVersions.Has "example.io/v1" }}"
`)
	ctx := context.Background()

	// Helm's own default is Kubernetes 1.20, which this chart refuses.
	if _, err := Render(ctx, dir, Options{Type: TypeHelm}); err == nil || !strings.Contains(err.Error(), "kubeVersion") {
		t.Fatalf("expected a kubeVersion error without cluster info, got %v", err)
	}

	objs, err := Render(ctx, dir, Options{Type: TypeHelm, Cluster: ClusterInfo{
		KubeVersion: "v1.33.1", APIVersions: []string{"v1", "apps/v1", "example.io/v1"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	data, _, _ := unstructured.NestedStringMap(objs[0].Object, "data")
	if data["kube"] != "v1.33.1" || data["hasExample"] != "true" {
		t.Fatalf("the chart did not see the cluster: %v", data)
	}
}
