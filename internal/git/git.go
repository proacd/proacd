// Package git talks to Git repositories: it checks connectivity and fetches a
// revision into a local directory. It uses go-git, so no git binary is needed
// for remote (http/https) repositories.
package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
)

// Auth holds credentials for HTTP(S) repositories.
// A token is sent as the password; when Username is empty a placeholder user is used,
// which is what GitHub, GitLab and Bitbucket accept for access tokens.
type Auth struct {
	Username string
	Password string
	Token    string
}

// Options configure how a repository is reached.
type Options struct {
	URL                   string
	Auth                  *Auth
	InsecureSkipTLSVerify bool
}

// Client is the entry point of the package. The zero value is ready to use.
type Client struct{}

const (
	remoteName = "origin"
	headRev    = "HEAD"
)

var shaPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

func (a *Auth) method() transport.AuthMethod {
	if a == nil {
		return nil
	}
	switch {
	case a.Token != "":
		user := a.Username
		if user == "" {
			user = "proacd"
		}
		return &http.BasicAuth{Username: user, Password: a.Token}
	case a.Username != "" || a.Password != "":
		return &http.BasicAuth{Username: a.Username, Password: a.Password}
	}
	return nil
}

// auth returns the credentials for the URL. They are HTTP credentials, so
// other transports (git://, file paths) get none instead of an error.
func (o Options) auth() transport.AuthMethod {
	u := strings.ToLower(o.URL)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return nil
	}
	return o.Auth.method()
}

func (o Options) list(ctx context.Context) ([]*plumbing.Reference, error) {
	remote := gogit.NewRemote(memory.NewStorage(), &config.RemoteConfig{
		Name: remoteName,
		URLs: []string{o.URL},
	})
	refs, err := remote.ListContext(ctx, &gogit.ListOptions{
		Auth:            o.auth(),
		InsecureSkipTLS: o.InsecureSkipTLSVerify,
	})
	if err != nil {
		return nil, fmt.Errorf("listing remote references of %s: %w", o.URL, err)
	}
	return refs, nil
}

// Check verifies that the repository is reachable with the given credentials.
func (c *Client) Check(ctx context.Context, o Options) error {
	_, err := o.list(ctx)
	return err
}

// Fetch downloads the given revision into dest and returns the resolved commit SHA.
// The revision may be empty or HEAD (default branch), a branch, a tag or a commit SHA.
func (c *Client) Fetch(ctx context.Context, o Options, revision, dest string) (string, error) {
	cloneOpts := &gogit.CloneOptions{
		URL:             o.URL,
		Auth:            o.auth(),
		InsecureSkipTLS: o.InsecureSkipTLSVerify,
		Tags:            gogit.NoTags,
	}

	var wantSHA string

	switch revision {
	case "", headRev:
		cloneOpts.Depth = 1
		cloneOpts.SingleBranch = true
	default:
		refs, err := o.list(ctx)
		if err != nil {
			return "", err
		}
		if name, ok := findRef(refs, revision); ok {
			cloneOpts.ReferenceName = name
			cloneOpts.Depth = 1
			cloneOpts.SingleBranch = true
		} else if shaPattern.MatchString(revision) {
			wantSHA = revision
		} else {
			return "", fmt.Errorf("revision %q not found in %s", revision, o.URL)
		}
	}

	repo, err := gogit.PlainCloneContext(ctx, dest, false, cloneOpts)
	if err != nil {
		return "", fmt.Errorf("cloning %s: %w", o.URL, err)
	}

	if wantSHA != "" {
		hash, err := repo.ResolveRevision(plumbing.Revision(wantSHA))
		if err != nil {
			return "", fmt.Errorf("commit %q not found in %s: %w", wantSHA, o.URL, err)
		}
		wt, err := repo.Worktree()
		if err != nil {
			return "", err
		}
		if err := wt.Checkout(&gogit.CheckoutOptions{Hash: *hash, Force: true}); err != nil {
			return "", fmt.Errorf("checking out %s: %w", wantSHA, err)
		}
		return hash.String(), nil
	}

	head, err := repo.Head()
	if err != nil {
		return "", errors.Join(errors.New("reading HEAD after clone"), err)
	}
	return head.Hash().String(), nil
}

// findRef returns the full reference name for a branch or tag called short.
func findRef(refs []*plumbing.Reference, short string) (plumbing.ReferenceName, bool) {
	short = strings.TrimPrefix(short, "refs/")
	for _, prefix := range []string{"heads/", "tags/"} {
		want := plumbing.ReferenceName("refs/" + prefix + strings.TrimPrefix(short, prefix))
		for _, r := range refs {
			if r.Name() == want {
				return want, true
			}
		}
	}
	return "", false
}

// BranchExists reports whether the remote has a branch with this name.
func (c *Client) BranchExists(ctx context.Context, o Options, branch string) (bool, error) {
	refs, err := o.list(ctx)
	if err != nil {
		return false, err
	}
	want := plumbing.NewBranchReferenceName(branch)
	for _, r := range refs {
		if r.Name() == want {
			return true, nil
		}
	}
	return false, nil
}

// CommitOptions describe a change that is written to Git.
type CommitOptions struct {
	// BaseBranch is the branch the change starts from.
	BaseBranch string
	// PushBranch is the branch that receives the commit. When it differs from
	// BaseBranch it is created from it.
	PushBranch string
	Message    string
	// AuthorName and AuthorEmail identify the commit author.
	AuthorName  string
	AuthorEmail string
}

// CommitAndPush clones the base branch, lets edit change the working tree,
// commits the result and pushes it. When edit leaves the tree unchanged nothing
// is pushed and the returned SHA is empty. If edit returns an error nothing is pushed.
func (c *Client) CommitAndPush(ctx context.Context, o Options, co CommitOptions, edit func(workdir string) error) (string, error) {
	if co.PushBranch == "" {
		co.PushBranch = co.BaseBranch
	}
	dir, err := os.MkdirTemp("", "proacd-commit-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	repo, err := gogit.PlainCloneContext(ctx, dir, false, &gogit.CloneOptions{
		URL:             o.URL,
		Auth:            o.auth(),
		InsecureSkipTLS: o.InsecureSkipTLSVerify,
		ReferenceName:   plumbing.NewBranchReferenceName(co.BaseBranch),
		SingleBranch:    true,
		Depth:           1,
		Tags:            gogit.NoTags,
	})
	if err != nil {
		return "", fmt.Errorf("cloning %s: %w", o.URL, err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		return "", err
	}
	if co.PushBranch != co.BaseBranch {
		if err := wt.Checkout(&gogit.CheckoutOptions{Branch: plumbing.NewBranchReferenceName(co.PushBranch), Create: true}); err != nil {
			return "", fmt.Errorf("creating branch %s: %w", co.PushBranch, err)
		}
	}

	if err := edit(dir); err != nil {
		return "", err
	}

	if err := wt.AddWithOptions(&gogit.AddOptions{All: true}); err != nil {
		return "", fmt.Errorf("staging changes: %w", err)
	}
	status, err := wt.Status()
	if err != nil {
		return "", err
	}
	if status.IsClean() {
		return "", nil
	}

	name, email := co.AuthorName, co.AuthorEmail
	if name == "" {
		name = "ProaCD"
	}
	if email == "" {
		email = "noreply@proacd.io"
	}
	hash, err := wt.Commit(co.Message, &gogit.CommitOptions{
		Author: &object.Signature{Name: name, Email: email, When: time.Now()},
	})
	if err != nil {
		return "", fmt.Errorf("committing: %w", err)
	}

	ref := plumbing.NewBranchReferenceName(co.PushBranch)
	err = repo.PushContext(ctx, &gogit.PushOptions{
		RemoteName:      remoteName,
		RefSpecs:        []config.RefSpec{config.RefSpec(ref + ":" + ref)},
		Auth:            o.auth(),
		InsecureSkipTLS: o.InsecureSkipTLSVerify,
	})
	if err != nil {
		return "", fmt.Errorf("pushing to %s: %w", co.PushBranch, err)
	}
	return hash.String(), nil
}
