package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/api"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
)

type staticVerifier map[string]auth.Identity

func (v staticVerifier) Verify(_ context.Context, raw string) (auth.Identity, error) {
	if id, ok := v[raw]; ok {
		return id, nil
	}
	return auth.Identity{}, auth.ErrUnauthenticated
}

// hub starts the real API handler on a fake Kubernetes client.
func hub(t *testing.T) *httptest.Server { return hubWith(t, nil) }

// hubWith is hub with a resolver for the clusters of applications, or none.
func hubWith(t *testing.T, clusters controller.ClusterResolver) *httptest.Server {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := gitopsv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	// The project and the cluster live in the namespace of the hub; what the project holds, in its own.
	hubMeta := func(name string) metav1.ObjectMeta { return metav1.ObjectMeta{Name: name, Namespace: "proacd-system"} }
	inProject := func(name string) metav1.ObjectMeta { return metav1.ObjectMeta{Name: name, Namespace: "proj-shop"} }
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&gitopsv1alpha1.Project{ObjectMeta: hubMeta("shop"), Spec: gitopsv1alpha1.ProjectSpec{Roles: []gitopsv1alpha1.ProjectRole{
			{Name: "all", Groups: []string{"team"}, Permissions: []string{"sync", "approve", "promote"}},
		}}},
		&gitopsv1alpha1.Application{ObjectMeta: inProject("web"), Spec: gitopsv1alpha1.ApplicationSpec{
			Project: "shop", Destination: gitopsv1alpha1.ApplicationDestination{Cluster: "dev", Namespace: "shop"},
		}, Status: gitopsv1alpha1.ApplicationStatus{
			SyncStatus: "OutOfSync", HealthStatus: "Healthy", Revision: "0123456789abcdef",
			OutOfSyncReason: "Deployment shop/web: spec.replicas is 2, want 3",
			History: []gitopsv1alpha1.SyncRecord{
				{ID: 1, Revision: "aaaaaaa1111111", Trigger: "Automated", SyncedAt: metav1.Time{Time: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}},
				{ID: 2, Revision: "0123456789abcdef", Trigger: "Manual", By: "ana@example.com", SyncedAt: metav1.Time{Time: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)}},
			},
		}},
		&gitopsv1alpha1.Pipeline{ObjectMeta: inProject("shop"), Spec: gitopsv1alpha1.PipelineSpec{Project: "shop", Stages: []gitopsv1alpha1.Stage{
			{Name: "dev", Environment: "dev"},
			{Name: "prod", Environment: "prod", Approval: &gitopsv1alpha1.Approval{Required: true}},
		}}, Status: gitopsv1alpha1.PipelineStatus{Stages: []gitopsv1alpha1.StageStatus{
			{Name: "prod", Phase: "WaitingApproval", Proposal: "abc123", Message: "1 file(s) differ"},
		}}},
		&gitopsv1alpha1.Pipeline{ObjectMeta: inProject("site"), Spec: gitopsv1alpha1.PipelineSpec{Project: "shop", Stages: []gitopsv1alpha1.Stage{
			{Name: "stg", Environment: "stg"},
			{Name: "prod", Environment: "prod", PromoteAfter: &metav1.Duration{Duration: 72 * time.Hour}},
		}}, Status: gitopsv1alpha1.PipelineStatus{Stages: []gitopsv1alpha1.StageStatus{
			{Name: "prod", Phase: "Scheduled", Proposal: "def456", PromoteAt: &metav1.Time{Time: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}},
		}}},
		&gitopsv1alpha1.Cluster{ObjectMeta: hubMeta("dev"), Status: gitopsv1alpha1.ClusterStatus{Connected: true, KubernetesVersion: "v1.36.0"}},
	).WithStatusSubresource(&gitopsv1alpha1.Application{}, &gitopsv1alpha1.Pipeline{}, &gitopsv1alpha1.Cluster{}).Build()

	srv := httptest.NewServer((&api.Server{
		Client:     c,
		Namespace:  "proacd-system",
		Verifier:   staticVerifier{"tok": {Subject: "1", Email: "ana@example.com", Groups: []string{"team"}}},
		Authorizer: auth.Authorizer{},
		Clusters:   clusters,
	}).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func run(t *testing.T, srv *httptest.Server, token, stdin string, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	e := &Env{
		Store: &Store{Path: filepath.Join(t.TempDir(), "s.json")},
		In:    strings.NewReader(stdin), Out: &out, Err: &errOut,
	}
	e.Client = func(context.Context) (*Client, error) {
		return &Client{Server: srv.URL, Token: func(context.Context) (string, error) { return token, nil }}, nil
	}
	cmd := NewRootCommand(e, "test")
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

func TestCommands(t *testing.T) {
	srv := hub(t)

	out, err := run(t, srv, "tok", "", "whoami")
	if err != nil || !strings.Contains(out, "ana@example.com") || !strings.Contains(out, "proacd-system/shop") {
		t.Errorf("whoami: %v\n%s", err, out)
	}

	out, err = run(t, srv, "tok", "", "app", "list")
	if err != nil || !strings.Contains(out, "web") || !strings.Contains(out, "OutOfSync") || !strings.Contains(out, "0123456") ||
		strings.Contains(out, "0123456789") {
		t.Errorf("app list: %v\n%s", err, out)
	}
	if out, _ = run(t, srv, "tok", "", "app", "list", "-p", "other"); strings.Contains(out, "web") {
		t.Errorf("project filter: %s", out)
	}
	if out, err = run(t, srv, "tok", "", "app", "get", "web", "-p", "shop"); err != nil || !strings.Contains(out, "web") {
		t.Errorf("app get in its project: %v\n%s", err, out)
	}

	out, err = run(t, srv, "tok", "", "app", "get", "web")
	if err != nil || !strings.Contains(out, "spec.replicas is 2, want 3") {
		t.Errorf("app get must show why it is out of sync: %v\n%s", err, out)
	}

	out, err = run(t, srv, "tok", "", "app", "list", "-o", "json")
	var apps []gitopsv1alpha1.Application
	if err != nil || json.Unmarshal([]byte(out), &apps) != nil || len(apps) != 1 {
		t.Errorf("json output: %v\n%s", err, out)
	}

	if out, err = run(t, srv, "tok", "", "app", "sync", "web"); err != nil || !strings.Contains(out, "Sync requested") {
		t.Errorf("sync: %v\n%s", err, out)
	}
	if _, err = run(t, srv, "tok", "", "app", "get", "ghost"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing app: %v", err)
	}

	out, err = run(t, srv, "tok", "", "pipeline", "get", "shop")
	if err != nil || !strings.Contains(out, "WaitingApproval") || !strings.Contains(out, "abc123") {
		t.Errorf("pipeline get: %v\n%s", err, out)
	}
	if out, err = run(t, srv, "tok", "", "pipeline", "list"); err != nil || !strings.Contains(out, "prod(WaitingApproval)") {
		t.Errorf("pipeline list: %v\n%s", err, out)
	}
	if out, err = run(t, srv, "tok", "", "cluster", "list"); err != nil || !strings.Contains(out, "true") || !strings.Contains(out, "v1.36.0") {
		t.Errorf("cluster list: %v\n%s", err, out)
	}
}

func TestPromoteAndPause(t *testing.T) {
	srv := hub(t)

	out, err := run(t, srv, "tok", "", "pipeline", "get", "site")
	if err != nil || !strings.Contains(out, "Promotes at 2026-12-04T09:00:00Z") {
		t.Errorf("pipeline get must say when the stage is promoted: %v\n%s", err, out)
	}
	if _, err = run(t, srv, "tok", "n\n", "pipeline", "promote", "site", "prod"); err == nil {
		t.Error("must not promote when the answer is no")
	}
	if _, err = run(t, srv, "tok", "", "pipeline", "promote", "shop", "prod", "-y"); err == nil || !strings.Contains(err.Error(), "no change waiting") {
		t.Errorf("a stage that is not waiting: %v", err)
	}
	if out, err = run(t, srv, "tok", "y\n", "pipeline", "promote", "site", "prod"); err != nil || !strings.Contains(out, "Promoting def456 into stage prod of site") {
		t.Errorf("promote: %v\n%s", err, out)
	}
	if out, err = run(t, srv, "tok", "", "pipeline", "pause", "site"); err != nil || !strings.Contains(out, "Paused site") {
		t.Errorf("pause: %v\n%s", err, out)
	}
	if out, err = run(t, srv, "tok", "", "pipeline", "resume", "site"); err != nil || !strings.Contains(out, "Resumed site") {
		t.Errorf("resume: %v\n%s", err, out)
	}
}

func TestHistoryAndRollback(t *testing.T) {
	srv := hub(t)

	out, err := run(t, srv, "tok", "", "app", "history", "web")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "0123456") || !strings.Contains(lines[1], "current") || !strings.Contains(lines[1], "ana@example.com") ||
		!strings.Contains(lines[2], "aaaaaaa") || strings.Contains(lines[2], "current") {
		t.Errorf("history is newest first with the current one marked:\n%s", out)
	}

	if _, err = run(t, srv, "tok", "n\n", "app", "rollback", "web", "1"); err == nil {
		t.Error("must not roll back when the answer is no")
	}
	if _, err = run(t, srv, "tok", "", "app", "rollback", "web", "x", "-y"); err == nil || !strings.Contains(err.Error(), "not the id") {
		t.Errorf("a bad id: %v", err)
	}
	if _, err = run(t, srv, "tok", "", "app", "rollback", "web", "9", "-y"); err == nil || !strings.Contains(err.Error(), "no sync 9") {
		t.Errorf("an id that is not in the history: %v", err)
	}
	if _, err = run(t, srv, "tok", "", "app", "rollback", "web", "2", "-y"); err == nil || !strings.Contains(err.Error(), "already at that revision") {
		t.Errorf("the current revision: %v", err)
	}
	if out, err = run(t, srv, "tok", "y\n", "app", "rollback", "web", "1"); err != nil || !strings.Contains(out, "from 0123456 to aaaaaaa") || !strings.Contains(out, "Rollback requested for proj-shop/web") {
		t.Errorf("rollback: %v\n%s", err, out)
	}
}

func TestApprove(t *testing.T) {
	t.Run("asks before approving the pending change", func(t *testing.T) {
		srv := hub(t)
		out, err := run(t, srv, "tok", "y\n", "pipeline", "approve", "shop", "prod")
		if err != nil || !strings.Contains(out, "abc123") || !strings.Contains(out, "Approved abc123") {
			t.Errorf("%v\n%s", err, out)
		}
	})
	t.Run("an answer other than yes stops", func(t *testing.T) {
		srv := hub(t)
		if _, err := run(t, srv, "tok", "n\n", "pipeline", "approve", "shop", "prod"); err == nil {
			t.Error("must not approve")
		}
		if _, err := run(t, srv, "tok", "", "pipeline", "approve", "shop", "prod"); err == nil {
			t.Error("no answer must not approve")
		}
	})
	t.Run("an explicit proposal needs no question", func(t *testing.T) {
		srv := hub(t)
		if _, err := run(t, srv, "tok", "", "pipeline", "approve", "shop", "prod", "--proposal", "abc123"); err != nil {
			t.Error(err)
		}
	})
	t.Run("a proposal that is not the pending one is refused", func(t *testing.T) {
		srv := hub(t)
		if _, err := run(t, srv, "tok", "", "pipeline", "approve", "shop", "prod", "--proposal", "zzz"); err == nil ||
			!strings.Contains(err.Error(), "409") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a stage with nothing waiting", func(t *testing.T) {
		srv := hub(t)
		if _, err := run(t, srv, "tok", "", "pipeline", "approve", "shop", "dev", "-y"); err == nil {
			t.Error("nothing to approve")
		}
	})
}

func TestUnauthorized(t *testing.T) {
	srv := hub(t)
	_, err := run(t, srv, "bad", "", "whoami")
	var apiErr *APIError
	if err == nil || !strings.Contains(err.Error(), "proa login") {
		t.Errorf("err = %v %v", err, apiErr)
	}
}

func TestStore(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "dir", "session.json")}
	if _, err := s.Load(); err != ErrNotLoggedIn {
		t.Errorf("err = %v", err)
	}
	if err := s.Save(&Session{Server: "https://x", IDToken: "t"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil || got.IDToken != "t" {
		t.Errorf("%+v %v", got, err)
	}
	if err := s.Delete(); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(); err != nil {
		t.Errorf("deleting twice must not fail: %v", err)
	}
}

// fakeIDP implements enough of an OIDC provider for the authorization code flow.
type fakeIDP struct {
	srv      *httptest.Server
	key      *rsa.PrivateKey
	refreshs atomic.Int32
	lifetime time.Duration
}

func newFakeIDP(t *testing.T) *fakeIDP {
	t.Helper()
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	p := &fakeIDP{key: key, lifetime: time.Hour}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": p.srv.URL, "jwks_uri": p.srv.URL + "/keys",
			"authorization_endpoint": p.srv.URL + "/auth", "token_endpoint": p.srv.URL + "/token",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/auth", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" {
			http.Error(w, "PKCE is required", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=the-code&state="+q.Get("state"), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if r.Form.Get("code") != "the-code" || r.Form.Get("code_verifier") == "" {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
		case "refresh_token":
			if r.Form.Get("refresh_token") != "refresh-1" {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			p.refreshs.Add(1)
		}
		signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
			(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k"))
		raw, _ := jwt.Signed(signer).Claims(map[string]any{
			"iss": p.srv.URL, "sub": "u1", "aud": "proacd", "email": "ana@example.com",
			"exp": time.Now().Add(p.lifetime).Unix(), "iat": time.Now().Unix(),
		}).Serialize()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "access", "token_type": "Bearer", "refresh_token": "refresh-1",
			"expires_in": 3600, "id_token": raw,
		})
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

func TestLoginAndRefresh(t *testing.T) {
	idp := newFakeIDP(t)
	hubSrv := httptest.NewServer((&api.Server{OIDCIssuer: idp.srv.URL, OIDCClientID: "proacd"}).Handler())
	defer hubSrv.Close()

	store := &Store{Path: filepath.Join(t.TempDir(), "s.json")}
	var out bytes.Buffer
	sess, err := Login(context.Background(), store, LoginOptions{
		Server: hubSrv.URL, Out: &out, Timeout: 10 * time.Second,
		// The "browser" follows the redirect to the local callback, like a user would.
		Open: func(u string) error {
			go func() {
				resp, err := http.Get(u)
				if err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sess.IDToken == "" || sess.RefreshToken != "refresh-1" || sess.Server != hubSrv.URL {
		t.Errorf("session = %+v", sess)
	}
	if !strings.Contains(out.String(), idp.srv.URL+"/auth") {
		t.Errorf("the sign in address must be shown: %s", out.String())
	}
	if saved, err := store.Load(); err != nil || saved.IDToken != sess.IDToken {
		t.Errorf("session not saved: %v", err)
	}

	t.Run("a fresh token is reused", func(t *testing.T) {
		got, err := Token(context.Background(), store)
		if err != nil || got.IDToken != sess.IDToken || idp.refreshs.Load() != 0 {
			t.Errorf("err=%v refreshes=%d", err, idp.refreshs.Load())
		}
	})

	t.Run("an expiring token is refreshed and saved", func(t *testing.T) {
		old := *sess
		old.Expiry = time.Now().Add(10 * time.Second)
		if err := store.Save(&old); err != nil {
			t.Fatal(err)
		}
		got, err := Token(context.Background(), store)
		if err != nil || idp.refreshs.Load() != 1 || time.Until(got.Expiry) < 30*time.Minute {
			t.Fatalf("err=%v refreshes=%d expiry=%v", err, idp.refreshs.Load(), got)
		}
		if saved, _ := store.Load(); saved.RefreshToken != "refresh-1" {
			t.Errorf("the refresh token must be kept: %+v", saved)
		}
	})

	t.Run("a session that cannot be refreshed asks to sign in again", func(t *testing.T) {
		bad := *sess
		bad.Expiry = time.Now().Add(-time.Hour)
		bad.RefreshToken = "revoked"
		_ = store.Save(&bad)
		if _, err := Token(context.Background(), store); err == nil || !strings.Contains(err.Error(), "proa login") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestLoginErrors(t *testing.T) {
	store := &Store{Path: filepath.Join(t.TempDir(), "s.json")}
	hubNoOIDC := httptest.NewServer((&api.Server{}).Handler())
	defer hubNoOIDC.Close()
	if _, err := Login(context.Background(), store, LoginOptions{Server: hubNoOIDC.URL}); err == nil ||
		!strings.Contains(err.Error(), "no OIDC provider") {
		t.Errorf("err = %v", err)
	}

	idp := newFakeIDP(t)
	hubSrv := httptest.NewServer((&api.Server{OIDCIssuer: idp.srv.URL, OIDCClientID: "proacd"}).Handler())
	defer hubSrv.Close()
	_, err := Login(context.Background(), store, LoginOptions{
		Server: hubSrv.URL, Timeout: 300 * time.Millisecond, Open: func(string) error { return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("err = %v", err)
	}
	if _, err := store.Load(); err != ErrNotLoggedIn {
		t.Error("a failed login must not save a session")
	}

	var _ client.Object = &gitopsv1alpha1.Cluster{}
}

const argoApp = `
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: web, namespace: argocd}
spec:
  project: shop
  source: {repoURL: "https://github.com/acme/cfg.git", path: apps/web, targetRevision: main}
  destination: {server: "https://kubernetes.default.svc", namespace: shop}
  syncPolicy:
    syncOptions: [ServerSideApply=true]
`

func runImport(t *testing.T, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	e := &Env{Store: &Store{Path: filepath.Join(t.TempDir(), "s.json")}, In: strings.NewReader(stdin), Out: &out, Err: &errOut}
	cmd := NewRootCommand(e, "test")
	cmd.SetArgs(append([]string{"import", "argocd"}, args...))
	err = cmd.ExecuteContext(context.Background())
	return out.String(), errOut.String(), err
}

func TestImportArgoCD(t *testing.T) {
	t.Run("from the standard input, without being signed in", func(t *testing.T) {
		out, errOut, err := runImport(t, argoApp, "-f", "-", "--hub-namespace", "gitops")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"kind: Application", "kind: Repository", "namespace: gitops", "namespace: proj-shop", "cluster: in-cluster", "repository: github-com-acme-cfg"} {
			if !strings.Contains(out, want) {
				t.Errorf("stdout lacks %q:\n%s", want, out)
			}
		}
		if !strings.Contains(errOut, "ServerSideApply=true") || !strings.Contains(errOut, "Project/shop") {
			t.Errorf("stderr must list what was not carried over:\n%s", errOut)
		}
	})

	t.Run("from files", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "apps.yaml")
		if err := os.WriteFile(path, []byte(argoApp), 0o600); err != nil {
			t.Fatal(err)
		}
		out, _, err := runImport(t, "", "-f", path)
		if err != nil || !strings.Contains(out, "name: web") {
			t.Errorf("%v\n%s", err, out)
		}
	})

	t.Run("strict fails on findings", func(t *testing.T) {
		if _, _, err := runImport(t, argoApp, "-f", "-", "--strict"); err == nil {
			t.Error("--strict must fail when something was not carried over")
		}
	})

	t.Run("skipped resources make the command fail but still print the rest", func(t *testing.T) {
		out, _, err := runImport(t, argoApp+"\n---\napiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\nmetadata: {name: fleet}\nspec: {}\n", "-f", "-")
		if err == nil || !strings.Contains(out, "name: web") {
			t.Errorf("err=%v\n%s", err, out)
		}
	})

	t.Run("input is required", func(t *testing.T) {
		if _, _, err := runImport(t, ""); err == nil {
			t.Error("a file is required")
		}
	})

	t.Run("cluster names", func(t *testing.T) {
		in := strings.Replace(argoApp, "https://kubernetes.default.svc", "https://10.0.0.5:6443", 1)
		out, _, err := runImport(t, in, "-f", "-", "--cluster", "https://10.0.0.5:6443=eu-west")
		if err != nil || !strings.Contains(out, "cluster: eu-west") {
			t.Errorf("%v\n%s", err, out)
		}
		if _, _, err := runImport(t, in, "-f", "-", "--cluster", "nonsense"); err == nil {
			t.Error("a malformed --cluster must fail")
		}
	})
}

type oneCluster struct{ target *controller.TargetCluster }

func (o oneCluster) Resolve(context.Context, string, string) (*controller.TargetCluster, error) {
	return o.target, nil
}

func TestAppResource(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(gvk, meta.RESTScopeNamespace)
	m, _ := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	live := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"replicas": int64(3)}}}
	live.SetGroupVersionKind(gvk)
	live.SetName("web")
	live.SetNamespace("shop")
	target := &controller.TargetCluster{
		Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{m.Resource: "DeploymentList"}, live),
		Mapper:  mapper,
	}
	srv := hubWith(t, oneCluster{target})
	// The test application has no resources in its status, so nothing of this cluster is part of it.
	c := &Client{Server: srv.URL, Token: func(context.Context) (string, error) { return "tok", nil }}
	if _, err := c.Resource(t.Context(), "proj-shop", "web", TreeNode{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "shop", Name: "web"}); err == nil {
		t.Error("an object the application does not run must not be read")
	}
	if _, err := run(t, srv, "tok", "", "app", "resource", "web", "web"); err == nil || !strings.Contains(err.Error(), "KIND/NAME") {
		t.Errorf("a bad reference: %v", err)
	}
	if _, err := run(t, srv, "tok", "", "app", "resource", "web", "Deployment/web"); err == nil || !strings.Contains(err.Error(), "does not run") {
		t.Errorf("an object that is not in the tree: %v", err)
	}
}

func TestPickNode(t *testing.T) {
	tree := []*TreeNode{
		{Kind: "Deployment", Namespace: "a", Name: "web", Children: []*TreeNode{{Kind: "Pod", Namespace: "a", Name: "web-1"}}},
		{Kind: "Service", Namespace: "a", Name: "web"},
		{Kind: "Service", Namespace: "b", Name: "web"},
	}
	if n, err := pickNode(tree, "pod", "web-1", ""); err != nil || n.Kind != "Pod" {
		t.Errorf("a child, by a kind in any case: %v %v", n, err)
	}
	if _, err := pickNode(tree, "Service", "web", ""); err == nil || !strings.Contains(err.Error(), "--resource-namespace") {
		t.Errorf("two objects match: %v", err)
	}
	if n, err := pickNode(tree, "Service", "web", "b"); err != nil || n.Namespace != "b" {
		t.Errorf("the namespace tells them apart: %v %v", n, err)
	}
	if _, err := pickNode(tree, "Pod", "nope", ""); err == nil {
		t.Error("an object that is not there")
	}
}
