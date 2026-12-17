package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

const repos = "/api/v1/namespaces/default/repositories"

func secretOf(t *testing.T, h *hub, name string) *corev1.Secret {
	t.Helper()
	var s corev1.Secret
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: "default", Name: name}, &s); err != nil {
		return nil
	}
	return &s
}

func TestAdministratorsCreateRepositoriesWithCredentials(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	code, out := h.do(t, "POST", repos, admin, map[string]any{
		"name":        "billing",
		"spec":        map[string]any{"url": "https://gitlab.com/acme/billing.git", "provider": "gitlab"},
		"credentials": map[string]any{"username": "oauth2", "token": "glpat-secret"},
	})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	if out["hasCredentials"] != true || out["managedCredentials"] != true {
		t.Fatalf("view = %v", out)
	}
	if strings.Contains(toJSON(out), "glpat-secret") {
		t.Fatalf("the token must never be sent back: %v", out)
	}
	s := secretOf(t, h, "billing-credentials")
	if s == nil || string(s.Data["token"]) != "glpat-secret" || string(s.Data["username"]) != "oauth2" || len(s.OwnerReferences) != 1 {
		t.Fatalf("secret = %+v", s)
	}
	var repo gitopsv1alpha1.Repository
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: "default", Name: "billing"}, &repo); err != nil || repo.Spec.SecretRef == nil || repo.Spec.SecretRef.Name != "billing-credentials" {
		t.Fatalf("repo = %v %+v", err, repo.Spec)
	}
	if code, _ := h.do(t, "POST", repos, admin, map[string]any{"name": "billing", "spec": map[string]any{"url": "https://x.example/a.git"}}); code != http.StatusConflict {
		t.Fatalf("same name twice: %d", code)
	}
}

func TestRepositoriesAreChecked(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	for url, ok := range map[string]bool{
		"https://github.com/acme/app.git": true, "git://github.com/acme/app.git": true,
		"file:///etc": false, "/etc/passwd": false, "javascript:alert(1)": false, "": false,
	} {
		code, out := h.do(t, "POST", repos, admin, map[string]any{"name": "r", "spec": map[string]any{"url": url}})
		if ok != (code == http.StatusCreated) {
			t.Errorf("%q: %d %v", url, code, out)
		}
		if code == http.StatusCreated {
			h.do(t, "DELETE", repos+"/r", admin, nil)
		}
	}
	if code, _ := h.do(t, "POST", repos, admin, map[string]any{"name": "Bad_Name", "spec": map[string]any{"url": "https://x.example/a.git"}}); code != http.StatusBadRequest {
		t.Errorf("a bad name: %d", code)
	}
	if code, _ := h.do(t, "POST", repos, admin, map[string]any{"name": "r", "spec": map[string]any{"url": "https://x.example/a.git", "apiURL": "ftp://x"}}); code != http.StatusBadRequest {
		t.Errorf("a bad API address: %d", code)
	}
}

func TestOnlyAdministratorsOfTheHubChangeRepositories(t *testing.T) {
	h := newHub(t)
	body := map[string]any{"name": "x", "spec": map[string]any{"url": "https://x.example/a.git"}}
	for _, user := range []string{"pam", "dana"} {
		tok := h.as(t, user)
		if code, _ := h.do(t, "POST", repos, tok, body); code != http.StatusForbidden {
			t.Errorf("%s creates: %d", user, code)
		}
		if code, _ := h.do(t, "PUT", repos+"/shop-config", tok, map[string]any{"spec": map[string]any{"url": "https://x.example/a.git"}}); code != http.StatusForbidden {
			t.Errorf("%s changes: %d", user, code)
		}
		if code, _ := h.do(t, "DELETE", repos+"/other-config", tok, nil); code != http.StatusForbidden {
			t.Errorf("%s deletes: %d", user, code)
		}
	}
}

func TestChangingRepositoryCredentials(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	spec := map[string]any{"url": "https://gitlab.com/acme/billing.git"}
	h.do(t, "POST", repos, admin, map[string]any{"name": "billing", "spec": spec, "credentials": map[string]any{"token": "one"}})

	// Without credentials in the body, the saved ones stay.
	spec["provider"] = "gitlab"
	if code, out := h.do(t, "PUT", repos+"/billing", admin, map[string]any{"spec": spec}); code != http.StatusOK || out["provider"] != "gitlab" || out["hasCredentials"] != true {
		t.Fatalf("update: %d %v", code, out)
	}
	if s := secretOf(t, h, "billing-credentials"); s == nil || string(s.Data["token"]) != "one" {
		t.Fatalf("the token stays: %+v", s)
	}
	// New ones replace them.
	if code, _ := h.do(t, "PUT", repos+"/billing", admin, map[string]any{"spec": spec, "credentials": map[string]any{"token": "two"}}); code != http.StatusOK {
		t.Fatal("replace")
	}
	if s := secretOf(t, h, "billing-credentials"); s == nil || string(s.Data["token"]) != "two" {
		t.Fatalf("the token is replaced: %+v", s)
	}
	// An existing Secret of the owner can be named instead; the one the hub kept goes away.
	spec["secret"] = "billing-own"
	if code, out := h.do(t, "PUT", repos+"/billing", admin, map[string]any{"spec": spec}); code != http.StatusOK || out["secret"] != "billing-own" {
		t.Fatalf("own secret: %d %v", code, out)
	}
	if secretOf(t, h, "billing-credentials") != nil {
		t.Fatal("the Secret the hub kept is deleted when it is no longer used")
	}
	// Credentials can be removed.
	delete(spec, "secret")
	if code, out := h.do(t, "PUT", repos+"/billing", admin, map[string]any{"spec": spec, "removeCredentials": true}); code != http.StatusOK || out["hasCredentials"] != false {
		t.Fatalf("remove: %d %v", code, out)
	}
}

func TestACredentialsSecretThatIsNotOursIsNotOverwritten(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	if err := h.c.Create(t.Context(), &corev1.Secret{ObjectMeta: objMeta("clash-credentials")}); err != nil {
		t.Fatal(err)
	}
	code, out := h.do(t, "POST", repos, admin, map[string]any{"name": "clash", "spec": map[string]any{"url": "https://x.example/a.git"}, "credentials": map[string]any{"token": "t"}})
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "not kept by ProaCD") {
		t.Fatalf("%d %v", code, out)
	}
	var repo gitopsv1alpha1.Repository
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: "default", Name: "clash"}, &repo); err == nil {
		t.Fatal("the repository is not left behind")
	}
}

func TestDeletingRepositories(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	h.do(t, "POST", shopApps, admin, shopApp("shop-dev"))
	if code, out := h.do(t, "DELETE", repos+"/shop-config", admin, nil); code != http.StatusConflict || !strings.Contains(out["error"].(string), "shop-dev") {
		t.Fatalf("in use: %d %v", code, out)
	}
	if code, _ := h.do(t, "DELETE", repos+"/other-config", admin, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := h.do(t, "DELETE", repos+"/other-config", admin, nil); code != http.StatusNotFound {
		t.Fatalf("twice: %d", code)
	}
}

func TestRepositoriesTellWhereTheyStand(t *testing.T) {
	h := newHub(t)
	h.do(t, "POST", shopApps, h.as(t, "admin"), shopApp("shop-dev"))
	_, out := h.do(t, "GET", "/api/v1/repositories", h.as(t, "pam"), nil)
	for _, it := range out["items"].([]any) {
		m := it.(map[string]any)
		if m["name"] == "shop-config" && (m["applications"] != float64(1) || m["hasCredentials"] != true) {
			t.Errorf("shop-config = %v", m)
		}
		if _, leaked := m["secret"]; leaked {
			t.Errorf("a project administrator does not see the name of the Secret: %v", m)
		}
	}
	_, out = h.do(t, "GET", "/api/v1/repositories", h.as(t, "admin"), nil)
	found := false
	for _, it := range out["items"].([]any) {
		if m := it.(map[string]any); m["name"] == "shop-config" && m["secret"] == "shop-token" {
			found = true
		}
	}
	if !found {
		t.Errorf("the administrator sees which Secret a repository uses: %v", out)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func objMeta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Namespace: "default"}
}

func TestTheHubClusterIsAlwaysListed(t *testing.T) {
	h := newHub(t)
	_, out := h.do(t, "GET", "/api/v1/clusters", h.as(t, "admin"), nil)
	items := out["items"].([]any)
	names := make([]string, 0, len(items))
	for _, it := range items {
		names = append(names, it.(map[string]any)["metadata"].(map[string]any)["name"].(string))
	}
	if names[0] != "in-cluster" || len(names) != 3 {
		t.Fatalf("clusters = %v: in-cluster comes first, with the two Cluster objects", names)
	}
}

// sshMaterial is a private key (optionally with a passphrase) and a known_hosts line.
func sshMaterial(t *testing.T, passphrase string) (key, knownHosts string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if passphrase != "" {
		block, err = gossh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	} else {
		block, err = gossh.MarshalPrivateKey(priv, "")
	}
	if err != nil {
		t.Fatal(err)
	}
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	host, _ := gossh.NewSignerFromKey(hostPriv)
	return string(pem.EncodeToMemory(block)), "github.com " + strings.TrimSpace(string(gossh.MarshalAuthorizedKey(host.PublicKey())))
}

func TestSSHRepositoriesNeedAKeyAndTheKnownHosts(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	key, known := sshMaterial(t, "")
	lockedKey, _ := sshMaterial(t, "s3cret")
	spec := map[string]any{"url": "git@github.com:acme/app.git"}
	create := func(name string, creds map[string]any) (int, map[string]any) {
		return h.do(t, "POST", repos, admin, map[string]any{"name": name, "spec": spec, "credentials": creds})
	}

	for name, c := range map[string]struct {
		creds map[string]any
		want  string
	}{
		"nothing":            {nil, "needs a private key"},
		"a token":            {map[string]any{"token": "t"}, "needs a private key"},
		"a bad known_hosts":  {map[string]any{"sshPrivateKey": key, "knownHosts": "nonsense"}, "known_hosts text"},
		"a bad key":          {map[string]any{"sshPrivateKey": "not a key", "knownHosts": known}, "not valid"},
		"a key with no pass": {map[string]any{"sshPrivateKey": lockedKey, "knownHosts": known}, "passphrase"},
		"a wrong passphrase": {map[string]any{"sshPrivateKey": lockedKey, "passphrase": "nope", "knownHosts": known}, "wrong"},
	} {
		code, out := create(fmt.Sprintf("case-%d", len(name)), c.creds)
		if msg, _ := out["error"].(string); code != http.StatusBadRequest || !strings.Contains(msg, c.want) {
			t.Errorf("%s: %d %v, want 400 containing %q", name, code, out, c.want)
		}
	}

	code, out := create("deploy", map[string]any{"sshPrivateKey": key, "knownHosts": known})
	if code != http.StatusCreated || out["ssh"] != true || out["hasCredentials"] != true {
		t.Fatalf("create: %d %v", code, out)
	}
	if strings.Contains(toJSON(out), "BEGIN") || strings.Contains(toJSON(out), "ssh-ed25519") {
		t.Fatalf("neither the key nor the host key is sent back: %v", out)
	}
	s := secretOf(t, h, "deploy-credentials")
	if s == nil || string(s.Data["ssh-privatekey"]) != key || string(s.Data["known_hosts"]) != known {
		t.Fatalf("secret = %+v", s)
	}

	// The host keys are optional: github.com, gitlab.com and bitbucket.org are known.
	if code, out := create("only-key", map[string]any{"sshPrivateKey": key}); code != http.StatusCreated {
		t.Fatalf("a key alone: %d %v", code, out)
	}
	// Locked keys work with their passphrase.
	if code, out := create("locked", map[string]any{"sshPrivateKey": lockedKey, "passphrase": "s3cret", "knownHosts": known}); code != http.StatusCreated {
		t.Fatalf("locked: %d %v", code, out)
	}
	// A Secret the owner keeps is not opened by the hub.
	spec["url"] = "ssh://git@host.example/x.git"
	if code, out := h.do(t, "POST", repos, admin, map[string]any{"name": "own", "spec": map[string]any{"url": "ssh://git@host.example/x.git", "secret": "my-ssh"}}); code != http.StatusCreated {
		t.Fatalf("own secret: %d %v", code, out)
	}
}

func TestChangingSSHRepositories(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	key, known := sshMaterial(t, "")
	_, otherKnown := sshMaterial(t, "")
	spec := map[string]any{"url": "git@github.com:acme/app.git"}
	h.do(t, "POST", repos, admin, map[string]any{"name": "deploy", "spec": spec, "credentials": map[string]any{"sshPrivateKey": key, "knownHosts": known}})

	// Only the known_hosts changes: the key stays.
	if code, out := h.do(t, "PUT", repos+"/deploy", admin, map[string]any{"spec": spec, "credentials": map[string]any{"knownHosts": otherKnown}}); code != http.StatusOK {
		t.Fatalf("update: %d %v", code, out)
	}
	s := secretOf(t, h, "deploy-credentials")
	if string(s.Data["ssh-privatekey"]) != key || string(s.Data["known_hosts"]) != otherKnown {
		t.Fatalf("what is not typed stays: %+v", s.Data)
	}
	// Changing another field keeps everything.
	spec["provider"] = "github"
	if code, _ := h.do(t, "PUT", repos+"/deploy", admin, map[string]any{"spec": spec}); code != http.StatusOK {
		t.Fatal("update keeps the credentials")
	}
	// An address over HTTPS no longer needs them; one over SSH, with HTTP credentials only, is refused.
	h.do(t, "POST", repos, admin, map[string]any{"name": "web", "spec": map[string]any{"url": "https://github.com/acme/app.git"}, "credentials": map[string]any{"token": "t"}})
	if code, out := h.do(t, "PUT", repos+"/web", admin, map[string]any{"spec": map[string]any{"url": "git@github.com:acme/app.git"}}); code != http.StatusBadRequest {
		t.Fatalf("a token does not reach an SSH address: %d %v", code, out)
	}
	// Removing the credentials of an SSH repository is refused too: it could not be reached.
	if code, _ := h.do(t, "PUT", repos+"/deploy", admin, map[string]any{"spec": spec, "removeCredentials": true}); code != http.StatusBadRequest {
		t.Fatalf("removing the key of an SSH address: %d", code)
	}
}
