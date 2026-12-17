package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
)

const hubNS = "proacd-system"

func localServer(t *testing.T) *httptest.Server {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := gitopsv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	user := func(name string, groups ...string) *gitopsv1alpha1.User {
		return &gitopsv1alpha1.User{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: hubNS},
			Spec:       gitopsv1alpha1.UserSpec{DisplayName: strings.ToUpper(name[:1]) + name[1:], Email: name + "@example.com", Groups: groups},
		}
	}
	secret := func(name string) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: name + "-password", Namespace: hubNS},
			Data:       map[string][]byte{"password": []byte("pass-" + name + "-1234")},
		}
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		user("admin", auth.AdminGroup), secret("admin"), user("dana", "nginx-devs"), secret("dana"),
	).Build()
	local := &auth.Local{Client: c, Namespace: hubNS, Key: bytes.Repeat([]byte("k"), 32), TTL: time.Hour}
	s := &Server{
		Client: c, Verifier: auth.Chain{local}, Local: local, Namespace: hubNS,
		Authorizer: auth.Authorizer{AdminGroups: []string{auth.AdminGroup}},
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv
}

func login(t *testing.T, srv *httptest.Server, contentType, body string) (int, map[string]any, http.Header) {
	t.Helper()
	req, _ := http.NewRequest("POST", srv.URL+"/api/v1/login", strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out, resp.Header
}

func TestPasswordLoginGivesASessionThatWorks(t *testing.T) {
	srv := localServer(t)

	if _, cfg := call(t, srv, "GET", "/api/v1/config", "", ""); cfg["passwordLogin"] != true {
		t.Fatalf("config = %v", cfg)
	}
	code, out, _ := login(t, srv, jsonType, `{"username":"dana","password":"pass-dana-1234"}`)
	if code != http.StatusOK || out["token"] == "" || out["name"] != "Dana" {
		t.Fatalf("login: %d %v", code, out)
	}
	token, _ := out["token"].(string)
	if strings.Contains(token, "pass-dana") {
		t.Fatal("the token contains the password")
	}
	code, me := call(t, srv, "GET", "/api/v1/me", token, "")
	if code != http.StatusOK || me["identity"].(map[string]any)["email"] != "dana@example.com" {
		t.Fatalf("me: %d %v", code, me)
	}
}

func TestPasswordLoginRefusals(t *testing.T) {
	srv := localServer(t)
	for name, tc := range map[string]struct {
		contentType, body string
		want              int
	}{
		"wrong password":   {jsonType, `{"username":"dana","password":"nope-nope-nope"}`, http.StatusUnauthorized},
		"unknown user":     {jsonType, `{"username":"ghost","password":"pass-dana-1234"}`, http.StatusUnauthorized},
		"missing password": {jsonType, `{"username":"dana"}`, http.StatusBadRequest},
		"not JSON":         {jsonType, `nope`, http.StatusBadRequest},
		"form post":        {"application/x-www-form-urlencoded", `username=dana&password=pass-dana-1234`, http.StatusUnsupportedMediaType},
	} {
		if code, _, _ := login(t, srv, tc.contentType, tc.body); code != tc.want {
			t.Errorf("%s: status = %d, want %d", name, code, tc.want)
		}
	}
}

func TestPasswordLoginSlowsDownGuessing(t *testing.T) {
	srv := localServer(t)
	var last int
	var header http.Header
	for range 6 {
		last, _, header = login(t, srv, jsonType, `{"username":"dana","password":"guess-guess-guess"}`)
	}
	if last != http.StatusTooManyRequests || header.Get("Retry-After") == "" {
		t.Fatalf("status = %d, Retry-After = %q", last, header.Get("Retry-After"))
	}
}

func TestOnlyAdministratorsListUsers(t *testing.T) {
	srv := localServer(t)
	token := func(user, pw string) string {
		_, out, _ := login(t, srv, jsonType, `{"username":"`+user+`","password":"`+pw+`"}`)
		tok, _ := out["token"].(string)
		return tok
	}
	if code, _ := call(t, srv, "GET", "/api/v1/users", token("dana", "pass-dana-1234"), ""); code != http.StatusForbidden {
		t.Errorf("a developer: status = %d", code)
	}
	code, out := call(t, srv, "GET", "/api/v1/users", token("admin", "pass-admin-1234"), "")
	items, _ := out["items"].([]any)
	if code != http.StatusOK || len(items) != 2 {
		t.Fatalf("an administrator: %d %v", code, out)
	}
	if strings.Contains(mustJSON(t, out), "pass-") {
		t.Fatal("the list shows a password")
	}
}

func TestPasswordLoginCanBeOff(t *testing.T) {
	srv, _ := setup(t)
	if _, cfg := call(t, srv, "GET", "/api/v1/config", "", ""); cfg["passwordLogin"] != false {
		t.Fatalf("config = %v", cfg)
	}
	if code, _, _ := login(t, srv, jsonType, `{"username":"a","password":"b"}`); code != http.StatusNotFound {
		t.Fatalf("status = %d", code)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
