package git

import (
	"slices"
	"testing"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func TestCreateTagNeverMovesOne(t *testing.T) {
	origin := t.TempDir()
	repo, err := gogit.PlainInit(origin, false)
	if err != nil {
		t.Fatal(err)
	}
	wt, _ := repo.Worktree()
	commit := func() string {
		h, err := wt.Commit("c", &gogit.CommitOptions{AllowEmptyCommits: true, Author: &object.Signature{Name: "a", Email: "a@example.com"}})
		if err != nil {
			t.Fatal(err)
		}
		return h.String()
	}
	first, second := commit(), commit()

	c, o := &Client{}, Options{URL: origin}
	if err := c.CreateTag(t.Context(), o, "v1.0.0", first, "Release", "ana"); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.ResolveRevision(plumbing.Revision("refs/tags/v1.0.0^{commit}")); err != nil || got.String() != first {
		t.Fatalf("tag: %v %v", got, err)
	}
	if err := c.CreateTag(t.Context(), o, "v1.0.0", first, "Release", "ana"); err != nil {
		t.Fatalf("the same tag again: %v", err)
	}
	if err := c.CreateTag(t.Context(), o, "v1.1.0", second[:8], "Release", "ana"); err != nil {
		t.Fatalf("a short commit: %v", err)
	}
	if got, err := repo.ResolveRevision(plumbing.Revision("refs/tags/v1.1.0^{commit}")); err != nil || got.String() != second {
		t.Fatalf("tag of a short commit: %v %v", got, err)
	}
	if err := c.CreateTag(t.Context(), o, "v1.0.0", second, "Release", "ana"); err == nil {
		t.Fatal("a tag must not move")
	}
	if tags, err := c.Tags(t.Context(), o); err != nil || !slices.Contains(tags, "v1.0.0") || !slices.Contains(tags, "v1.1.0") || len(tags) != 2 {
		t.Fatalf("tags: %v %v", tags, err)
	}
	if err := c.CreateTag(t.Context(), o, "bad name", first, "Release", "ana"); err == nil {
		t.Fatal("the name must be checked")
	}
}
