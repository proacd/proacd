package git

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCache(t *testing.T) {
	remote := newRemote(t)
	write := func(content string) string {
		t.Helper()
		sha, err := (&Client{}).CommitAndPush(t.Context(), Options{URL: remote}, CommitOptions{BaseBranch: "main", Message: content, InitEmpty: true}, func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "file"), []byte(content), 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
		return sha
	}
	client := &Client{Cache: &Cache{}}
	read := func(revision string) (string, string) {
		t.Helper()
		dest := filepath.Join(t.TempDir(), "out")
		sha, err := client.Fetch(t.Context(), Options{URL: remote}, revision, dest)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dest, "file"))
		if err != nil {
			t.Fatal(err)
		}
		return sha, string(data)
	}

	first := write("one")
	for range 2 {
		if sha, got := read("main"); sha != first || got != "one" {
			t.Fatalf("read %s %q", sha, got)
		}
	}
	if len(client.Cache.keys) != 1 {
		t.Fatalf("kept %d checkouts", len(client.Cache.keys))
	}
	// A new commit on the branch is seen at once, and the old one is still served from the copy.
	second := write("two")
	if sha, got := read("main"); sha != second || got != "two" {
		t.Fatalf("after a push: %s %q", sha, got)
	}
	if sha, got := read(first); sha != first || got != "one" {
		t.Fatalf("the old commit: %s %q", sha, got)
	}
}
