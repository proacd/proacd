package render

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Applications are rendered at the same time: run with -race, this says whether the renderers bear it.
func TestRendersAtTheSameTime(t *testing.T) {
	overlay, chart := t.TempDir(), t.TempDir()
	for path, text := range map[string]string{
		filepath.Join(overlay, "kustomization.yaml"):     "resources: [cm.yaml]\nnamePrefix: web-\n",
		filepath.Join(overlay, "cm.yaml"):                "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n",
		filepath.Join(chart, "Chart.yaml"):               "apiVersion: v2\nname: web\nversion: 1.0.0\n",
		filepath.Join(chart, "templates", "config.yaml"): "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for range 8 {
		for _, dir := range []string{overlay, chart} {
			wg.Go(func() {
				if _, err := Render(t.Context(), dir, Options{}); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
}
