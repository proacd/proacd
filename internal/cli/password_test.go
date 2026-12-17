package cli

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/api"
	"github.com/proacd/proacd/internal/auth"
)

// passwordHub is a hub with one user, ana, whose password is "correct-horse".
func passwordHub(t *testing.T) *httptest.Server {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := gitopsv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&gitopsv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "ana", Namespace: "proacd-system"}, Spec: gitopsv1alpha1.UserSpec{Groups: []string{"team"}}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "ana-password", Namespace: "proacd-system"}, Data: map[string][]byte{"password": []byte("correct-horse")}},
	).Build()
	local := &auth.Local{Client: c, Namespace: "proacd-system", Key: bytes.Repeat([]byte("k"), 32), TTL: time.Hour}
	srv := httptest.NewServer((&api.Server{Client: c, Verifier: auth.Chain{local}, Local: local, Namespace: "proacd-system", Authorizer: auth.Authorizer{}}).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func login(t *testing.T, srv *httptest.Server, store *Store, env func(*Env), stdin string, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	e := &Env{Store: store, In: strings.NewReader(stdin), Out: &out, Err: &errOut}
	if env != nil {
		env(e)
	}
	cmd := NewRootCommand(e, "test")
	cmd.SetArgs(append([]string{"login", "--server", srv.URL}, args...))
	err := cmd.ExecuteContext(context.Background())
	return out.String(), errOut.String(), err
}

func TestPasswordLogin(t *testing.T) {
	srv := passwordHub(t)
	store := &Store{Path: filepath.Join(t.TempDir(), "s.json")}

	out, _, err := login(t, srv, store, nil, "correct-horse\n", "--username", "ana", "--password-stdin")
	if err != nil || !strings.Contains(out, "as ana") {
		t.Fatalf("login: %q %v", out, err)
	}
	sess, err := store.Load()
	if err != nil || sess.IDToken == "" || sess.Issuer != "" || !sess.Expiry.After(time.Now()) {
		t.Fatalf("session = %+v %v", sess, err)
	}
	if strings.Contains(readFile(t, store.Path), "correct-horse") {
		t.Error("the password must never be saved")
	}

	// The saved session works for the next commands, with no identity provider involved.
	got, err := Token(context.Background(), store)
	if err != nil || got.IDToken != sess.IDToken {
		t.Fatalf("token = %+v %v", got, err)
	}
	c := &Client{Server: srv.URL, Token: func(ctx context.Context) (string, error) {
		s, err := Token(ctx, store)
		if err != nil {
			return "", err
		}
		return s.IDToken, nil
	}}
	me, err := c.Me(context.Background())
	if err != nil || me.Identity.Subject != "ana" || len(me.Identity.Groups) != 1 {
		t.Fatalf("me = %+v %v", me, err)
	}
}

func TestPasswordLoginAsksForWhatIsMissing(t *testing.T) {
	srv := passwordHub(t)
	store := &Store{Path: filepath.Join(t.TempDir(), "s.json")}
	var asked string
	ask := func(e *Env) {
		e.ReadPassword = func(p string) (string, error) { asked = p; return "correct-horse", nil }
	}
	// With no flag, the hub having no identity provider means a password; the user name is asked on stdin.
	_, errOut, err := login(t, srv, store, ask, "ana\n")
	if err != nil || asked == "" || !strings.Contains(errOut, "User name") {
		t.Fatalf("%q %q %v", asked, errOut, err)
	}

	t.Setenv("PROA_PASSWORD", "correct-horse")
	_ = store.Delete()
	asked = ""
	if _, _, err := login(t, srv, store, ask, "", "-u", "ana"); err != nil || asked != "" {
		t.Fatalf("the environment variable is used before asking: %q %v", asked, err)
	}
}

func TestPasswordLoginFailures(t *testing.T) {
	srv := passwordHub(t)
	store := &Store{Path: filepath.Join(t.TempDir(), "s.json")}

	_, _, err := login(t, srv, store, nil, "wrong\n", "-u", "ana", "--password-stdin")
	if err == nil || !strings.Contains(err.Error(), "wrong user name or password") {
		t.Fatalf("err = %v", err)
	}
	if _, err := store.Load(); err != ErrNotLoggedIn {
		t.Error("a failed login must not save a session")
	}
	var last error
	for range 6 {
		_, _, last = login(t, srv, store, nil, "wrong\n", "-u", "ana", "--password-stdin")
	}
	if last == nil || !strings.Contains(last.Error(), "too many failed attempts") {
		t.Errorf("err = %v", last)
	}
	if _, _, err := login(t, srv, store, nil, "\n", "-u", "ana", "--password-stdin"); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("an empty password: %v", err)
	}
}

func TestPasswordLoginIsOnlyForHubsThatAcceptIt(t *testing.T) {
	store := &Store{Path: filepath.Join(t.TempDir(), "s.json")}
	oidcOnly := httptest.NewServer((&api.Server{OIDCIssuer: "https://idp.example", OIDCClientID: "proacd"}).Handler())
	defer oidcOnly.Close()
	if _, _, err := login(t, oidcOnly, store, nil, "x\n", "-u", "ana", "--password-stdin"); err == nil || !strings.Contains(err.Error(), "does not accept passwords") {
		t.Errorf("err = %v", err)
	}
	passwordOnly := passwordHub(t)
	if _, _, err := login(t, passwordOnly, store, nil, "", "--sso"); err == nil || !strings.Contains(err.Error(), "no OIDC provider") {
		t.Errorf("err = %v", err)
	}
}

func TestExpiredPasswordSession(t *testing.T) {
	store := &Store{Path: filepath.Join(t.TempDir(), "s.json")}
	if err := store.Save(&Session{Server: "https://x", IDToken: "t", Expiry: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err := Token(context.Background(), store); err == nil || !strings.Contains(err.Error(), "proa login") {
		t.Errorf("err = %v", err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
