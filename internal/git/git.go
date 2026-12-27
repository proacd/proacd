// Package git talks to Git repositories: it checks connectivity and fetches a
// revision into a local directory. It uses go-git, so no git binary is needed
// for remote (http/https) repositories.
package git

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage/memory"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Auth holds the credentials of a repository: a token or a user name and password for HTTP(S) addresses,
// a private key for SSH ones.
// A token is sent as the password; when Username is empty a placeholder user is used,
// which is what GitHub, GitLab and Bitbucket accept for access tokens.
type Auth struct {
	Username string
	Password string
	Token    string

	// SSHPrivateKey is a PEM private key, used for ssh:// and git@host:path addresses.
	SSHPrivateKey string
	// Passphrase unlocks SSHPrivateKey, when it is encrypted.
	Passphrase string
	// KnownHosts holds the lines of a known_hosts file that vouch for the server of this repository. When set it
	// is the only thing trusted. When empty, HubKnownHosts and the keys of the public Git hosts are used.
	KnownHosts string
	// HubKnownHosts holds the host keys the administrators of the hub trust for all repositories.
	HubKnownHosts string
}

// builtinKnownHosts holds the host keys of GitHub, GitLab.com and Bitbucket Cloud, so that repositories there
// need only a private key.
//
//go:embed known_hosts
var builtinKnownHosts string

// BuiltinKnownHosts returns the host keys that come with ProaCD.
func BuiltinKnownHosts() string { return builtinKnownHosts }

// trustedHosts says which host keys vouch for the server of this repository.
func (a *Auth) trustedHosts() string {
	if strings.TrimSpace(a.KnownHosts) != "" {
		return a.KnownHosts
	}
	return a.HubKnownHosts + "\n" + builtinKnownHosts
}

// explain says how to fix a refusal of the server's host key, in the words of the user.
func explain(err error) error {
	if unknown, ok := errors.AsType[*knownhosts.KeyError](err); ok {
		if len(unknown.Want) == 0 {
			return fmt.Errorf("the host key of the server is not trusted: add its known_hosts to the repository, or to the %s ConfigMap of the hub (%w)", KnownHostsConfigMap, err)
		}
		return fmt.Errorf("the host key of the server is not the one that is trusted: it may have changed, or someone is answering in its place (%w)", err)
	}
	return err
}

// Options configure how a repository is reached.
type Options struct {
	URL                   string
	Auth                  *Auth
	InsecureSkipTLSVerify bool
}

// Client is the entry point of the package. The zero value is ready to use.
type Client struct {
	// Cache, when set, spares downloading again a commit that was downloaded before.
	Cache *Cache
}

const (
	// KnownHostsConfigMap is the ConfigMap, in the namespace of the hub, whose key known_hosts holds the host keys
	// trusted for every repository.
	KnownHostsConfigMap = "proacd-ssh-known-hosts"
	remoteName          = "origin"
	// defaultSSHUser is the user Git hosts expect over SSH when the address names none.
	defaultSSHUser = "git"
	headRev        = "HEAD"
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

// scpLike matches git@host:path, the short form of an SSH address.
var scpLike = regexp.MustCompile(`^(?:([A-Za-z0-9._-]+)@)?([A-Za-z0-9.-]+):[^/\s][^\s]*$|^([A-Za-z0-9._-]+)@([A-Za-z0-9.-]+):/[^\s]*$`)

// IsSSH says whether the address is reached over SSH.
func IsSSH(url string) bool {
	u := strings.ToLower(url)
	if strings.HasPrefix(u, "ssh://") {
		return true
	}
	return !strings.Contains(u, "://") && strings.Contains(url, "@") && scpLike.MatchString(url)
}

// sshUser is the user the address names, or "git".
func sshUser(url, fallback string) string {
	rest := strings.TrimPrefix(strings.TrimPrefix(url, "ssh://"), "SSH://")
	if i := strings.Index(rest, "@"); i > 0 && !strings.ContainsAny(rest[:i], "/:") {
		return rest[:i]
	}
	if fallback != "" {
		return fallback
	}
	return defaultSSHUser
}

// PublicKey gives the public half of a private key, as a Git host asks for it in a deploy key.
func PublicKey(key, passphrase string) (string, error) {
	signer, err := parseKey(key, passphrase)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(gossh.MarshalAuthorizedKey(signer.PublicKey()))), nil
}

// ValidateKey checks that the private key can be read with the passphrase.
func ValidateKey(key, passphrase string) error {
	_, err := parseKey(key, passphrase)
	return err
}

func parseKey(key, passphrase string) (gossh.Signer, error) {
	var signer gossh.Signer
	var err error
	if passphrase != "" {
		signer, err = gossh.ParsePrivateKeyWithPassphrase([]byte(key), []byte(passphrase))
	} else {
		signer, err = gossh.ParsePrivateKey([]byte(key))
	}
	var missing *gossh.PassphraseMissingError
	switch {
	case errors.As(err, &missing):
		return nil, errors.New("the private key is protected by a passphrase: enter it")
	case err != nil:
		return nil, errors.New("the private key is not valid or the passphrase is wrong")
	}
	return signer, nil
}

// hostKeyCallback checks the server against the known_hosts lines. They are written to a file only because
// the library reads them from one; it is gone as soon as they are loaded.
func hostKeyCallback(knownHosts string) (gossh.HostKeyCallback, error) {
	f, err := os.CreateTemp("", "proacd-known-hosts-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err := f.WriteString(knownHosts + "\n"); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	cb, err := knownhosts.New(f.Name())
	if err != nil {
		return nil, errors.New("the known_hosts text is not valid: " + err.Error())
	}
	return cb, nil
}

// ValidateKnownHosts checks that the text holds at least one host key.
func ValidateKnownHosts(text string) error {
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if _, err := hostKeyCallback(line); err != nil {
			return err
		}
		return nil
	}
	return errors.New("the known_hosts text has no host key")
}

// auth returns how to authenticate to the address: HTTP credentials for http(s), the key for SSH, and nothing
// for other transports. An SSH address without a key is an error: the library would otherwise fall back to
// whatever agent the process can reach. The server is always checked against known host keys.
func (o Options) auth() (transport.AuthMethod, error) {
	if IsSSH(o.URL) {
		a := o.Auth
		if a == nil || a.SSHPrivateKey == "" {
			return nil, errors.New("this address is reached over SSH and needs a private key")
		}
		signer, err := parseKey(a.SSHPrivateKey, a.Passphrase)
		if err != nil {
			return nil, err
		}
		cb, err := hostKeyCallback(a.trustedHosts())
		if err != nil {
			return nil, err
		}
		return &gitssh.PublicKeys{
			User: sshUser(o.URL, a.Username), Signer: signer,
			HostKeyCallbackHelper: gitssh.HostKeyCallbackHelper{HostKeyCallback: cb},
		}, nil
	}
	u := strings.ToLower(o.URL)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return nil, nil
	}
	return o.Auth.method(), nil
}

func (o Options) list(ctx context.Context) ([]*plumbing.Reference, error) {
	am, err := o.auth()
	if err != nil {
		return nil, err
	}
	remote := gogit.NewRemote(memory.NewStorage(), &config.RemoteConfig{
		Name: remoteName,
		URLs: []string{o.URL},
	})
	refs, err := remote.ListContext(ctx, &gogit.ListOptions{
		Auth:            am,
		InsecureSkipTLS: o.InsecureSkipTLSVerify,
	})
	if err != nil {
		return nil, fmt.Errorf("listing remote references of %s: %w", o.URL, explain(err))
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
	// Which commit is wanted. A branch is asked to the server every time; a commit needs no asking.
	var refs []*plumbing.Reference
	sha := ""
	if shaPattern.MatchString(revision) && len(revision) == 40 {
		sha = revision
	}
	if sha == "" {
		var err error
		if refs, err = o.list(ctx); err != nil {
			return "", err
		}
		sha = branchHead(refs, revision)
	}
	if c.Cache != nil && sha != "" && c.Cache.copyTo(cacheKey(o, sha), dest) {
		return sha, nil
	}
	got, err := c.download(ctx, o, revision, dest, refs)
	if err == nil && c.Cache != nil {
		c.Cache.keep(cacheKey(o, got), dest)
	}
	return got, err
}

// branchHead is the commit a branch (or the default one) is at, or empty when the revision is something else: a tag
// may point at an object that is not the commit.
func branchHead(refs []*plumbing.Reference, revision string) string {
	name := plumbing.HEAD
	if revision != "" && revision != headRev {
		found, ok := findRef(refs, revision)
		if !ok || !found.IsBranch() {
			return ""
		}
		name = found
	}
	// HEAD names a branch, which holds the commit.
	for range 2 {
		for _, r := range refs {
			if r.Name() != name {
				continue
			}
			if r.Type() == plumbing.HashReference {
				return r.Hash().String()
			}
			name = r.Target()
			break
		}
	}
	return ""
}

// download clones the revision into dest. refs are the references of the server, when already listed.
func (c *Client) download(ctx context.Context, o Options, revision, dest string, refs []*plumbing.Reference) (string, error) {
	am, err := o.auth()
	if err != nil {
		return "", err
	}
	cloneOpts := &gogit.CloneOptions{
		URL:             o.URL,
		Auth:            am,
		InsecureSkipTLS: o.InsecureSkipTLSVerify,
		Tags:            gogit.NoTags,
	}

	var wantSHA string

	switch revision {
	case "", headRev:
		cloneOpts.Depth = 1
		cloneOpts.SingleBranch = true
	default:
		if refs == nil {
			if refs, err = o.list(ctx); err != nil {
				return "", err
			}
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
		return "", fmt.Errorf("cloning %s: %w", o.URL, explain(err))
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

// CreateTag creates an annotated tag on a commit and pushes it. A tag that already is on that commit is left as
// it is; one that is elsewhere is never moved.
func (c *Client) CreateTag(ctx context.Context, o Options, name, commit, message, author string) error {
	ref := plumbing.NewTagReferenceName(name)
	if err := ref.Validate(); err != nil || strings.HasPrefix(name, "-") {
		return fmt.Errorf("%q is not a valid tag name", name)
	}
	if !shaPattern.MatchString(commit) {
		return fmt.Errorf("%q is not a commit", commit)
	}
	am, err := o.auth()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "proacd-tag-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	repo, err := gogit.PlainCloneContext(ctx, dir, true, &gogit.CloneOptions{
		URL: o.URL, Auth: am, InsecureSkipTLS: o.InsecureSkipTLSVerify, Tags: gogit.AllTags,
	})
	if err != nil {
		return fmt.Errorf("cloning %s: %w", o.URL, explain(err))
	}
	hash, err := repo.ResolveRevision(plumbing.Revision(commit))
	if err != nil {
		return fmt.Errorf("the commit %s is not in %s", commit, o.URL)
	}
	if at, err := repo.ResolveRevision(plumbing.Revision(ref + "^{commit}")); err == nil {
		if *at != *hash {
			return fmt.Errorf("the tag %s already exists on another commit (%s)", name, at.String()[:7])
		}
		return nil
	}
	if author == "" {
		author = "ProaCD"
	}
	if _, err := repo.CreateTag(name, *hash, &gogit.CreateTagOptions{
		Tagger:  &object.Signature{Name: author, Email: "noreply@proacd.io", When: time.Now()},
		Message: message,
	}); err != nil {
		return fmt.Errorf("creating the tag %s: %w", name, err)
	}
	err = repo.PushContext(ctx, &gogit.PushOptions{
		RemoteName:      remoteName,
		RefSpecs:        []config.RefSpec{config.RefSpec(ref + ":" + ref)},
		Auth:            am,
		InsecureSkipTLS: o.InsecureSkipTLSVerify,
	})
	if err != nil {
		return fmt.Errorf("pushing the tag %s: %w", name, explain(err))
	}
	return nil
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
	// InitEmpty lets the change be the first commit of a repository that has none, on BaseBranch.
	InitEmpty bool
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

	am, err := o.auth()
	if err != nil {
		return "", err
	}
	repo, err := gogit.PlainCloneContext(ctx, dir, false, &gogit.CloneOptions{
		URL:             o.URL,
		Auth:            am,
		InsecureSkipTLS: o.InsecureSkipTLSVerify,
		ReferenceName:   plumbing.NewBranchReferenceName(co.BaseBranch),
		SingleBranch:    true,
		Depth:           1,
		Tags:            gogit.NoTags,
	})
	if co.InitEmpty && errors.Is(err, transport.ErrEmptyRemoteRepository) {
		repo, err = initRepository(dir, o.URL, co.BaseBranch)
	}
	if err != nil {
		return "", fmt.Errorf("cloning %s: %w", o.URL, explain(err))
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
		Auth:            am,
		InsecureSkipTLS: o.InsecureSkipTLSVerify,
	})
	if err != nil {
		return "", fmt.Errorf("pushing to %s: %w", co.PushBranch, explain(err))
	}
	return hash.String(), nil
}

// initRepository starts a repository whose first commit goes to branch of url. The clone that found url empty
// may have left files behind, so it starts over.
func initRepository(dir, url, branch string) (*gogit.Repository, error) {
	if err := os.RemoveAll(filepath.Join(dir, ".git")); err != nil {
		return nil, err
	}
	repo, err := gogit.PlainInitWithOptions(dir, &gogit.PlainInitOptions{
		InitOptions: gogit.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName(branch)},
	})
	if err != nil {
		return nil, err
	}
	_, err = repo.CreateRemote(&config.RemoteConfig{Name: remoteName, URLs: []string{url}})
	return repo, err
}

// Tags lists the names of the tags of a repository, without cloning it.
func (c *Client) Tags(ctx context.Context, o Options) ([]string, error) {
	am, err := o.auth()
	if err != nil {
		return nil, err
	}
	remote := gogit.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: remoteName, URLs: []string{o.URL}})
	refs, err := remote.ListContext(ctx, &gogit.ListOptions{Auth: am, InsecureSkipTLS: o.InsecureSkipTLSVerify})
	if err != nil {
		return nil, fmt.Errorf("listing the tags of %s: %w", o.URL, explain(err))
	}
	var tags []string
	for _, ref := range refs {
		// An annotated tag is listed twice: by itself and, ending in ^{}, by its commit.
		if name := ref.Name(); name.IsTag() && !strings.HasSuffix(name.String(), "^{}") {
			tags = append(tags, name.Short())
		}
	}
	return tags, nil
}
