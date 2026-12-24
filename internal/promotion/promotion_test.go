package promotion

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestComputeAndApplyFile(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "dev.yaml"), filepath.Join(dir, "prod.yaml")
	write := func(name, content string) {
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(src, "tag: v2\n")
	plan, err := ComputeFile(src, dst, "prod.yaml")
	if err != nil || plan.Empty() || !plan.Changes[0].Created {
		t.Fatalf("a target that does not exist yet is created: %+v %v", plan, err)
	}
	write(dst, "tag: v1\n")
	plan, err = ComputeFile(src, dst, "prod.yaml")
	if err != nil || plan.Empty() || plan.Changes[0].Created || plan.Paths()[0] != "prod.yaml" {
		t.Fatalf("plan = %+v %v", plan, err)
	}

	write(src, "tag: v3\n")
	if _, err := ApplyFile(src, dst, "prod.yaml", plan.ID); !errors.Is(err, ErrStale) {
		t.Fatalf("what was approved changed: %v", err)
	}
	plan, _ = ComputeFile(src, dst, "prod.yaml")
	if _, err := ApplyFile(src, dst, "prod.yaml", plan.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "tag: v3\n" {
		t.Fatalf("target = %q", got)
	}
	if again, err := ComputeFile(src, dst, "prod.yaml"); err != nil || !again.Empty() || again.ID != "" {
		t.Fatalf("nothing is left to do: %+v %v", again, err)
	}
	if _, err := ComputeFile(filepath.Join(dir, "none"), dst, "prod.yaml"); err == nil {
		t.Fatal("a source that does not exist is an error")
	}
}
