package promotion

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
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

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestValidatePatterns(t *testing.T) {
	for _, bad := range [][]string{nil, {""}, {"/etc/passwd"}, {"../x"}, {"a/../../x"}, {`a\b`}, {"[bad"}} {
		if err := ValidatePatterns(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	if err := ValidatePatterns([]string{"image.yaml", "values/*.yaml"}); err != nil {
		t.Errorf("valid patterns rejected: %v", err)
	}
}

func TestCompute(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "dev"), filepath.Join(root, "stg")
	write(t, src, "image.yaml", "tag: v2\n")
	write(t, src, "values/app.yaml", "a: 1\n")
	write(t, src, "replicas.yaml", "replicas: 1\n") // not selected
	write(t, dst, "image.yaml", "tag: v1\n")
	write(t, dst, "replicas.yaml", "replicas: 5\n")
	write(t, dst, "only-here.yaml", "keep: me\n")

	plan, err := Compute(src, dst, []string{"image.yaml", "values/*.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"image.yaml", "values/app.yaml"}; !reflect.DeepEqual(plan.Paths(), want) {
		t.Fatalf("paths = %v, want %v", plan.Paths(), want)
	}
	if plan.Changes[0].Created || !plan.Changes[1].Created {
		t.Errorf("created flags wrong: %+v", plan.Changes)
	}
	if plan.ID == "" || len(plan.ID) != 12 {
		t.Errorf("id = %q", plan.ID)
	}

	again, _ := Compute(src, dst, []string{"image.yaml", "values/*.yaml"})
	if again.ID != plan.ID {
		t.Error("the id must be stable")
	}
	write(t, src, "image.yaml", "tag: v3\n")
	changed, _ := Compute(src, dst, []string{"image.yaml", "values/*.yaml"})
	if changed.ID == plan.ID {
		t.Error("the id must change with the content")
	}
}

func TestComputeUpToDate(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "dev"), filepath.Join(root, "stg")
	write(t, src, "image.yaml", "tag: v1\n")
	write(t, dst, "image.yaml", "tag: v1\n")
	plan, err := Compute(src, dst, []string{"image.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Empty() || plan.ID != "" {
		t.Errorf("expected an empty plan, got %+v", plan)
	}
}

func TestComputeMissingSource(t *testing.T) {
	if _, err := Compute(filepath.Join(t.TempDir(), "nope"), t.TempDir(), []string{"x"}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestApply(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "dev"), filepath.Join(root, "stg")
	write(t, src, "image.yaml", "tag: v2\n")
	write(t, src, "values/app.yaml", "a: 1\n")
	write(t, dst, "image.yaml", "tag: v1\n")
	write(t, dst, "replicas.yaml", "replicas: 5\n")
	patterns := []string{"image.yaml", "values/*.yaml"}

	planned, _ := Compute(src, dst, patterns)

	// A stale approval writes nothing.
	if _, err := Apply(src, dst, patterns, "000000000000"); !errors.Is(err, ErrStale) {
		t.Fatalf("err = %v, want ErrStale", err)
	}
	if read(t, dst, "image.yaml") != "tag: v1\n" {
		t.Fatal("a stale apply must not write")
	}

	if _, err := Apply(src, dst, patterns, planned.ID); err != nil {
		t.Fatal(err)
	}
	if read(t, dst, "image.yaml") != "tag: v2\n" || read(t, dst, "values/app.yaml") != "a: 1\n" {
		t.Error("files were not copied")
	}
	if read(t, dst, "replicas.yaml") != "replicas: 5\n" {
		t.Error("files outside the patterns must stay as they are")
	}
	if plan, _ := Compute(src, dst, patterns); !plan.Empty() {
		t.Error("the environments should be in sync after apply")
	}
}

func TestFileLayoutCopiesTheWholeFileUnderAnotherName(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	src := write("chart/values-dev.yaml", "tag: v2\n")
	dst := filepath.Join(root, "chart", "values-stg.yaml")

	plan, err := ComputeFile(src, dst, "chart/values-stg.yaml")
	if err != nil || plan.Empty() || !plan.Changes[0].Created || plan.Paths()[0] != "chart/values-stg.yaml" {
		t.Fatalf("a missing target is created: %+v %v", plan, err)
	}
	if _, err := ApplyFile(src, dst, "chart/values-stg.yaml", "stale"); err != ErrStale {
		t.Fatalf("a plan that changed is refused: %v", err)
	}
	if _, err := ApplyFile(src, dst, "chart/values-stg.yaml", plan.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "tag: v2\n" {
		t.Fatalf("copied = %q", b)
	}
	again, err := ComputeFile(src, dst, "chart/values-stg.yaml")
	if err != nil || !again.Empty() || again.ID != "" {
		t.Fatalf("up to date: %+v %v", again, err)
	}
	if _, err := ComputeFile(filepath.Join(root, "nope.yaml"), dst, "x"); err == nil {
		t.Fatal("a missing source is an error")
	}
	write("chart/values-stg.yaml", "tag: v1\n")
	if p, _ := ComputeFile(src, dst, "chart/values-stg.yaml"); p.Empty() || p.Changes[0].Created {
		t.Fatalf("a different target is changed: %+v", p)
	}
}
