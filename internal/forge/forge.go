// Package forge opens and follows pull requests (GitHub) and merge requests
// (GitLab), so a promotion can be reviewed where the team already reviews code.
package forge

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const fieldBody = "body"

// Providers.
const (
	GitHub = "github"
	GitLab = "gitlab"
)

// ErrNoProvider is returned when the kind of host cannot be told from its address.
var ErrNoProvider = errors.New("cannot tell if the repository is on GitHub or GitLab: set spec.provider on the Repository")

// State of a pull request.
const (
	StateOpen   = "open"
	StateMerged = "merged"
	StateClosed = "closed"
)

// PullRequest is a pull request or merge request.
type PullRequest struct {
	URL   string
	State string
}

// New describes the pull request to open.
type New struct {
	Title       string
	Description string
	Head        string // source branch
	Base        string // target branch
}

// Client talks to one repository on a host.
type Client interface {
	// Find returns the most recent pull request opened from head, in any state, or nil.
	Find(ctx context.Context, head string) (*PullRequest, error)
	// Create opens a pull request.
	Create(ctx context.Context, in New) (*PullRequest, error)
}

// Options tell how to reach a repository's host.
type Options struct {
	// RepoURL is the clone URL of the repository.
	RepoURL string
	// Provider is github or gitlab. Empty means detect it from RepoURL.
	Provider string
	// APIURL is the base of the host API. Empty means the usual one.
	APIURL string
	// Token authenticates API calls.
	Token                 string
	InsecureSkipTLSVerify bool
	// HTTP, when set, replaces the default client (tests).
	HTTP *http.Client
}

// Detect tells the provider of a repository from its address.
func Detect(repoURL string) (string, error) {
	u, err := url.Parse(repoURL)
	if err != nil || u.Hostname() == "" {
		return "", ErrNoProvider
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "github.com" || strings.HasPrefix(host, "github."):
		return GitHub, nil
	case host == "gitlab.com" || strings.Contains(host, "gitlab"):
		return GitLab, nil
	}
	return "", ErrNoProvider
}

// NewClient builds a client for a repository.
func NewClient(o Options) (Client, error) {
	provider := o.Provider
	if provider == "" {
		var err error
		if provider, err = Detect(o.RepoURL); err != nil {
			return nil, err
		}
	}
	if o.Token == "" {
		return nil, errors.New("opening pull requests needs an access token in the repository Secret (key token, or password)")
	}
	u, err := url.Parse(o.RepoURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid repository URL %q", o.RepoURL)
	}
	path := strings.Trim(strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git"), "/")
	if path == "" {
		return nil, fmt.Errorf("repository URL %q has no path", o.RepoURL)
	}

	hc := o.HTTP
	if hc == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		if o.InsecureSkipTLSVerify {
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // opt-in, per Repository
		}
		hc = &http.Client{Timeout: 30 * time.Second, Transport: tr}
	}
	base := &api{http: hc, token: o.Token}

	switch provider {
	case GitLab:
		base.base = strings.TrimRight(o.APIURL, "/")
		if base.base == "" {
			base.base = u.Scheme + "://" + u.Host
		}
		return &gitlab{api: base, project: url.PathEscape(path)}, nil
	case GitHub:
		base.base = strings.TrimRight(o.APIURL, "/")
		if base.base == "" {
			if strings.EqualFold(u.Hostname(), "github.com") {
				base.base = "https://api.github.com"
			} else {
				base.base = u.Scheme + "://" + u.Host + "/api/v3"
			}
		}
		owner, repo, ok := strings.Cut(path, "/")
		if !ok || strings.Contains(repo, "/") {
			return nil, fmt.Errorf("repository URL %q is not owner/repo", o.RepoURL)
		}
		return &github{api: base, owner: owner, repo: repo}, nil
	}
	return nil, fmt.Errorf("unknown provider %q", provider)
}

// api is the little HTTP client both providers share.
type api struct {
	http  *http.Client
	base  string
	token string
}

// Error is a failed API call.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message) }

func (a *api) do(ctx context.Context, method, path string, header map[string]string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if err != nil {
		return err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return &Error{Status: resp.StatusCode, Message: apiMessage(data)}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// apiMessage extracts the error text hosts send, without echoing whole bodies.
func apiMessage(data []byte) string {
	var m struct {
		Message any    `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(data, &m) == nil {
		switch v := m.Message.(type) {
		case string:
			return v
		case nil:
		default:
			if b, err := json.Marshal(v); err == nil {
				return string(b)
			}
		}
		if m.Error != "" {
			return m.Error
		}
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// --- GitLab -----------------------------------------------------------------

type gitlab struct {
	*api
	project string // URL-escaped path
}

type glMR struct {
	WebURL string `json:"web_url"`
	State  string `json:"state"`
}

func (g *gitlab) hdr() map[string]string { return map[string]string{"PRIVATE-TOKEN": g.token} }

func (m glMR) pr() *PullRequest {
	state := StateClosed
	switch m.State {
	case "opened":
		state = StateOpen
	case "merged":
		state = StateMerged
	}
	return &PullRequest{URL: m.WebURL, State: state}
}

func (g *gitlab) Find(ctx context.Context, head string) (*PullRequest, error) {
	var mrs []glMR
	q := url.Values{"source_branch": {head}, "order_by": {"created_at"}, "sort": {"desc"}, "per_page": {"1"}}
	if err := g.do(ctx, http.MethodGet, "/api/v4/projects/"+g.project+"/merge_requests?"+q.Encode(), g.hdr(), nil, &mrs); err != nil {
		return nil, fmt.Errorf("looking for a merge request: %w", err)
	}
	if len(mrs) == 0 {
		return nil, nil
	}
	return mrs[0].pr(), nil
}

func (g *gitlab) Create(ctx context.Context, in New) (*PullRequest, error) {
	var mr glMR
	body := map[string]any{
		"source_branch": in.Head, "target_branch": in.Base, "title": in.Title,
		"description": in.Description, "remove_source_branch": true,
	}
	if err := g.do(ctx, http.MethodPost, "/api/v4/projects/"+g.project+"/merge_requests", g.hdr(), body, &mr); err != nil {
		return nil, fmt.Errorf("opening the merge request: %w", err)
	}
	return mr.pr(), nil
}

// --- GitHub -----------------------------------------------------------------

type github struct {
	*api
	owner, repo string
}

type ghPR struct {
	HTMLURL  string  `json:"html_url"`
	State    string  `json:"state"`
	MergedAt *string `json:"merged_at"`
}

func (g *github) hdr() map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + g.token, "Accept": "application/vnd.github+json",
		"X-GitHub-Api-Version": "2022-11-28",
	}
}

func (p ghPR) pr() *PullRequest {
	state := StateClosed
	switch {
	case p.MergedAt != nil:
		state = StateMerged
	case p.State == "open":
		state = StateOpen
	}
	return &PullRequest{URL: p.HTMLURL, State: state}
}

func (g *github) Find(ctx context.Context, head string) (*PullRequest, error) {
	var prs []ghPR
	q := url.Values{"head": {g.owner + ":" + head}, "state": {"all"}, "sort": {"created"}, "direction": {"desc"}, "per_page": {"1"}}
	path := fmt.Sprintf("/repos/%s/%s/pulls?%s", url.PathEscape(g.owner), url.PathEscape(g.repo), q.Encode())
	if err := g.do(ctx, http.MethodGet, path, g.hdr(), nil, &prs); err != nil {
		return nil, fmt.Errorf("looking for a pull request: %w", err)
	}
	if len(prs) == 0 {
		return nil, nil
	}
	return prs[0].pr(), nil
}

func (g *github) Create(ctx context.Context, in New) (*PullRequest, error) {
	var p ghPR
	body := map[string]any{"title": in.Title, "head": in.Head, "base": in.Base, fieldBody: in.Description}
	path := fmt.Sprintf("/repos/%s/%s/pulls", url.PathEscape(g.owner), url.PathEscape(g.repo))
	if err := g.do(ctx, http.MethodPost, path, g.hdr(), body, &p); err != nil {
		return nil, fmt.Errorf("opening the pull request: %w", err)
	}
	return p.pr(), nil
}
