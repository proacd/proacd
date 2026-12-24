package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadEnvironments(t *testing.T) {
	file := filepath.Join(t.TempDir(), "prod.yaml")
	if err := os.WriteFile(file, []byte("replicas: 4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readEnvironments([]string{"dev", "prod"}, []string{"prod=" + file})
	if err != nil || len(got) != 2 || got[0].Values != "" || got[1].Values != "replicas: 4\n" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range []string{"stg=" + file, "prod", "prod=/does/not/exist"} {
		if _, err := readEnvironments([]string{"dev", "prod"}, []string{bad}); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}
