package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// newRepo creates a local repository with two commits, a branch and a tag.
// It returns the repository path, the first commit and the latest commit.
func newRepo(t *testing.T) (path, first, last string) {
	t.Helper()
	path = t.TempDir()
	repo, err := gogit.PlainInitWithOptions(path, &gogit.PlainInitOptions{
		InitOptions: gogit.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
	})
	if err != nil {
		t.Fatal(err)
	}
	wt, _ := repo.Worktree()
	sig := &object.Signature{Name: "t", Email: "t@example.com", When: time.Now()}

	commit := func(content string) string {
		if err := os.WriteFile(filepath.Join(path, "file.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := wt.Add("file.txt"); err != nil {
			t.Fatal(err)
		}
		h, err := wt.Commit(content, &gogit.CommitOptions{Author: sig})
		if err != nil {
			t.Fatal(err)
		}
		return h.String()
	}

	first = commit("one")
	if _, err := repo.CreateTag("v1", plumbing.NewHash(first), nil); err != nil {
		t.Fatal(err)
	}
	last = commit("two")
	return path, first, last
}

func TestCheck(t *testing.T) {
	path, _, _ := newRepo(t)
	c := &Client{}
	if err := c.Check(context.Background(), Options{URL: path}); err != nil {
		t.Fatalf("expected reachable repository: %v", err)
	}
	if err := c.Check(context.Background(), Options{URL: filepath.Join(path, "nope")}); err == nil {
		t.Fatal("expected an error for a missing repository")
	}
}

func TestFetch(t *testing.T) {
	path, first, last := newRepo(t)
	c := &Client{}

	tests := []struct {
		name     string
		revision string
		wantSHA  string
		wantFile string
	}{
		{"default branch", "", last, "two"},
		{"HEAD", "HEAD", last, "two"},
		{"branch", "main", last, "two"},
		{"tag", "v1", first, "one"},
		{"full sha", first, first, "one"},
		{"short sha", first[:9], first, "one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "checkout")
			sha, err := c.Fetch(context.Background(), Options{URL: path}, tt.revision, dest)
			if err != nil {
				t.Fatal(err)
			}
			if sha != tt.wantSHA {
				t.Errorf("sha = %s, want %s", sha, tt.wantSHA)
			}
			got, err := os.ReadFile(filepath.Join(dest, "file.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.wantFile {
				t.Errorf("file = %q, want %q", got, tt.wantFile)
			}
		})
	}

	t.Run("unknown revision", func(t *testing.T) {
		_, err := c.Fetch(context.Background(), Options{URL: path}, "does-not-exist", filepath.Join(t.TempDir(), "x"))
		if err == nil {
			t.Fatal("expected an error")
		}
	})
}

// newRemote creates a bare repository with one commit on main, plus a helper to read files from a branch.
func newRemote(t *testing.T) string {
	t.Helper()
	bare := t.TempDir()
	if _, err := gogit.PlainInitWithOptions(bare, &gogit.PlainInitOptions{
		Bare:        true,
		InitOptions: gogit.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
	}); err != nil {
		t.Fatal(err)
	}
	seed := t.TempDir()
	repo, err := gogit.PlainInit(seed, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName("main"))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "env.yaml"), []byte("tag: v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wt, _ := repo.Worktree()
	if _, err := wt.Add("env.yaml"); err != nil {
		t.Fatal(err)
	}
	if _, err := wt.Commit("seed", &gogit.CommitOptions{Author: &object.Signature{Name: "t", Email: "t@example.com", When: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{bare}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Push(&gogit.PushOptions{RemoteName: "origin", RefSpecs: []config.RefSpec{"refs/heads/main:refs/heads/main"}}); err != nil {
		t.Fatal(err)
	}
	return bare
}

func fileAt(t *testing.T, remote, revision, name string) string {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "x")
	if _, err := (&Client{}).Fetch(context.Background(), Options{URL: remote}, revision, dest); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dest, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCommitAndPush(t *testing.T) {
	remote := newRemote(t)
	c := &Client{}
	ctx := context.Background()
	write := func(content string) func(string) error {
		return func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "env.yaml"), []byte(content), 0o644)
		}
	}

	t.Run("pushes to the base branch", func(t *testing.T) {
		sha, err := c.CommitAndPush(ctx, Options{URL: remote}, CommitOptions{BaseBranch: "main", Message: "promote"}, write("tag: v2\n"))
		if err != nil || sha == "" {
			t.Fatalf("sha=%q err=%v", sha, err)
		}
		if got := fileAt(t, remote, "main", "env.yaml"); got != "tag: v2\n" {
			t.Errorf("main has %q", got)
		}
	})

	t.Run("does nothing when the tree is unchanged", func(t *testing.T) {
		sha, err := c.CommitAndPush(ctx, Options{URL: remote}, CommitOptions{BaseBranch: "main", Message: "noop"}, write("tag: v2\n"))
		if err != nil || sha != "" {
			t.Fatalf("sha=%q err=%v", sha, err)
		}
	})

	t.Run("pushes to a new branch and leaves the base alone", func(t *testing.T) {
		sha, err := c.CommitAndPush(ctx, Options{URL: remote}, CommitOptions{BaseBranch: "main", PushBranch: "promote/x", Message: "promote"}, write("tag: v3\n"))
		if err != nil || sha == "" {
			t.Fatalf("sha=%q err=%v", sha, err)
		}
		if got := fileAt(t, remote, "promote/x", "env.yaml"); got != "tag: v3\n" {
			t.Errorf("branch has %q", got)
		}
		if got := fileAt(t, remote, "main", "env.yaml"); got != "tag: v2\n" {
			t.Errorf("main changed to %q", got)
		}
		ok, err := c.BranchExists(ctx, Options{URL: remote}, "promote/x")
		if err != nil || !ok {
			t.Errorf("BranchExists = %v, %v", ok, err)
		}
		ok, _ = c.BranchExists(ctx, Options{URL: remote}, "promote/none")
		if ok {
			t.Error("a missing branch must not exist")
		}
	})

	t.Run("does not push when edit fails", func(t *testing.T) {
		_, err := c.CommitAndPush(ctx, Options{URL: remote}, CommitOptions{BaseBranch: "main", PushBranch: "promote/fail", Message: "x"},
			func(string) error { return os.ErrInvalid })
		if err == nil {
			t.Fatal("expected an error")
		}
		if ok, _ := c.BranchExists(ctx, Options{URL: remote}, "promote/fail"); ok {
			t.Error("nothing must be pushed when edit fails")
		}
	})
}

func TestAuthOnlyForHTTP(t *testing.T) {
	creds := &Auth{Username: "u", Token: "t"}
	for url, want := range map[string]bool{
		"https://example.com/r.git": true, "HTTP://example.com/r.git": true,
		"git://127.0.0.1/r.git": false, "/tmp/r.git": false, "file:///tmp/r.git": false,
	} {
		am, err := (Options{URL: url, Auth: creds}).auth()
		if err != nil {
			t.Fatal(err)
		}
		if got := am != nil; got != want {
			t.Errorf("auth for %q: %v, want %v", url, got, want)
		}
	}
}

func TestCommitAndPushStartsAnEmptyRepository(t *testing.T) {
	remote := t.TempDir()
	if _, err := gogit.PlainInit(remote, true); err != nil {
		t.Fatal(err)
	}
	c, o := &Client{}, Options{URL: remote}
	edit := func(dir string) error { return os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600) }
	if _, err := c.CommitAndPush(context.Background(), o, CommitOptions{BaseBranch: "main", Message: "first"}, edit); err == nil {
		t.Fatal("an empty repository must be refused unless asked for")
	}
	sha, err := c.CommitAndPush(context.Background(), o, CommitOptions{BaseBranch: "main", Message: "first", InitEmpty: true}, edit)
	if err != nil || sha == "" {
		t.Fatalf("%q, %v", sha, err)
	}
	if got, err := c.Fetch(context.Background(), o, "main", filepath.Join(t.TempDir(), "out")); err != nil || got != sha {
		t.Fatalf("fetched %q, %v", got, err)
	}
}
