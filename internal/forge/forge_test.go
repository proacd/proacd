package forge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDetect(t *testing.T) {
	for url, want := range map[string]string{
		"https://github.com/acme/repo.git":      GitHub,
		"https://github.example.com/acme/repo":  GitHub,
		"https://gitlab.com/group/repo.git":     GitLab,
		"https://gitlab.example.com/g/s/repo":   GitLab,
		"https://git.example.com/acme/repo.git": "",
		"not a url":                             "",
	} {
		got, err := Detect(url)
		if want == "" {
			if !errors.Is(err, ErrNoProvider) {
				t.Errorf("Detect(%q) = %q, %v; want ErrNoProvider", url, got, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("Detect(%q) = %q, %v; want %q", url, got, err, want)
		}
	}
}

type call struct {
	method, path, query string
	header              http.Header
	body                map[string]any
}

// server records requests and answers with a canned body.
func server(t *testing.T, status int, response string) (*httptest.Server, *[]call) {
	t.Helper()
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := call{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, header: r.Header.Clone()}
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			_ = json.Unmarshal(b, &c.body)
		}
		calls = append(calls, c)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, response)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestGitLab(t *testing.T) {
	ctx := context.Background()

	t.Run("create", func(t *testing.T) {
		srv, calls := server(t, 201, `{"web_url":"https://gitlab.example.com/g/s/repo/-/merge_requests/7","state":"opened"}`)
		c, err := NewClient(Options{RepoURL: "https://gitlab.example.com/g/s/repo.git", Provider: GitLab, APIURL: srv.URL, Token: "glpat-x"})
		if err != nil {
			t.Fatal(err)
		}
		pr, err := c.Create(ctx, New{Title: "Promote", Description: "body", Head: "proacd/x", Base: "main"})
		if err != nil || pr.State != StateOpen || pr.URL == "" {
			t.Fatalf("pr=%+v err=%v", pr, err)
		}
		got := (*calls)[0]
		if got.method != "POST" || got.path != "/api/v4/projects/g%2Fs%2Frepo/merge_requests" {
			t.Errorf("request = %s %s", got.method, got.path)
		}
		if got.header.Get("PRIVATE-TOKEN") != "glpat-x" {
			t.Error("the token must be sent in PRIVATE-TOKEN")
		}
		if got.body["source_branch"] != "proacd/x" || got.body["target_branch"] != "main" ||
			got.body["remove_source_branch"] != true || got.body["title"] != "Promote" {
			t.Errorf("body = %v", got.body)
		}
	})

	t.Run("find maps the states", func(t *testing.T) {
		for state, want := range map[string]string{"opened": StateOpen, "merged": StateMerged, "closed": StateClosed, "locked": StateClosed} {
			srv, calls := server(t, 200, `[{"web_url":"u","state":"`+state+`"}]`)
			c, _ := NewClient(Options{RepoURL: "https://gitlab.com/g/repo", APIURL: srv.URL, Token: "t"})
			pr, err := c.Find(ctx, "proacd/x")
			if err != nil || pr == nil || pr.State != want {
				t.Errorf("%s: pr=%+v err=%v", state, pr, err)
			}
			if q := (*calls)[0].query; q == "" || (*calls)[0].method != "GET" {
				t.Errorf("query = %q", q)
			}
		}
	})

	t.Run("find with none", func(t *testing.T) {
		srv, _ := server(t, 200, `[]`)
		c, _ := NewClient(Options{RepoURL: "https://gitlab.com/g/repo", APIURL: srv.URL, Token: "t"})
		if pr, err := c.Find(ctx, "x"); pr != nil || err != nil {
			t.Errorf("pr=%v err=%v", pr, err)
		}
	})

	t.Run("errors carry the host message", func(t *testing.T) {
		srv, _ := server(t, 409, `{"message":["Another open merge request already exists for this source branch"]}`)
		c, _ := NewClient(Options{RepoURL: "https://gitlab.com/g/repo", APIURL: srv.URL, Token: "t"})
		_, err := c.Create(ctx, New{})
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.Status != 409 || apiErr.Message == "" {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("an unauthorized token", func(t *testing.T) {
		srv, _ := server(t, 401, `{"message":"401 Unauthorized"}`)
		c, _ := NewClient(Options{RepoURL: "https://gitlab.com/g/repo", APIURL: srv.URL, Token: "bad"})
		if _, err := c.Find(ctx, "x"); err == nil {
			t.Error("must fail")
		}
	})
}

func TestGitHub(t *testing.T) {
	ctx := context.Background()

	t.Run("create", func(t *testing.T) {
		srv, calls := server(t, 201, `{"html_url":"https://github.com/acme/repo/pull/3","state":"open","merged_at":null}`)
		c, err := NewClient(Options{RepoURL: "https://github.com/acme/repo.git", APIURL: srv.URL, Token: "ghp_x"})
		if err != nil {
			t.Fatal(err)
		}
		pr, err := c.Create(ctx, New{Title: "Promote", Description: "body", Head: "proacd/x", Base: "main"})
		if err != nil || pr.State != StateOpen {
			t.Fatalf("pr=%+v err=%v", pr, err)
		}
		got := (*calls)[0]
		if got.path != "/repos/acme/repo/pulls" || got.header.Get("Authorization") != "Bearer ghp_x" {
			t.Errorf("request = %s %v", got.path, got.header)
		}
		if got.body["head"] != "proacd/x" || got.body["base"] != "main" || got.body["body"] != "body" {
			t.Errorf("body = %v", got.body)
		}
	})

	t.Run("find tells merged from closed", func(t *testing.T) {
		for body, want := range map[string]string{
			`[{"html_url":"u","state":"open","merged_at":null}]`:                     StateOpen,
			`[{"html_url":"u","state":"closed","merged_at":"2026-01-01T00:00:00Z"}]`: StateMerged,
			`[{"html_url":"u","state":"closed","merged_at":null}]`:                   StateClosed,
		} {
			srv, calls := server(t, 200, body)
			c, _ := NewClient(Options{RepoURL: "https://github.com/acme/repo", APIURL: srv.URL, Token: "t"})
			pr, err := c.Find(ctx, "proacd/x")
			if err != nil || pr == nil || pr.State != want {
				t.Errorf("%s: pr=%+v err=%v", body, pr, err)
			}
			if q := (*calls)[0].query; q == "" {
				t.Error("the head filter must be sent")
			}
		}
	})
}

func TestNewClientErrors(t *testing.T) {
	cases := map[string]Options{
		"no provider":     {RepoURL: "https://git.example.com/a/b", Token: "t"},
		"no token":        {RepoURL: "https://gitlab.com/a/b"},
		"no path":         {RepoURL: "https://gitlab.com/", Token: "t"},
		"github subgroup": {RepoURL: "https://github.com/a/b/c", Token: "t"},
		"unknown":         {RepoURL: "https://x.com/a/b", Provider: "bitbucket", Token: "t"},
	}
	for name, o := range cases {
		if _, err := NewClient(o); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := NewClient(Options{RepoURL: "https://git.example.com/a/b", Provider: GitLab, Token: "t"}); err != nil {
		t.Errorf("an explicit provider needs no detection: %v", err)
	}
}
