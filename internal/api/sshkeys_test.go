package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

func newKey(t *testing.T) string {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := gossh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block))
}

func TestOneSSHKeyServesManyRepositories(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	const keys = "/api/v1/ssh-keys"
	private := newKey(t)

	if code, _ := h.do(t, "POST", keys, h.as(t, "pam"), map[string]any{"name": "deploy", "privateKey": private}); code != http.StatusForbidden {
		t.Fatalf("only administrators of the hub keep keys: %d", code)
	}
	if code, _ := h.do(t, "POST", keys, admin, map[string]any{"name": "deploy", "privateKey": "nope"}); code != http.StatusBadRequest {
		t.Fatalf("a key that does not open: %d", code)
	}
	code, out := h.do(t, "POST", keys, admin, map[string]any{"name": "deploy", "privateKey": private})
	if code != http.StatusCreated || !strings.HasPrefix(out["publicKey"].(string), "ssh-ed25519 ") || strings.Contains(toJSON(out), "PRIVATE") {
		t.Fatalf("create: %d %v", code, out)
	}

	for _, name := range []string{"api", "web"} {
		code, out = h.do(t, "POST", repos, admin, map[string]any{"name": name, "spec": map[string]any{"url": "git@gitlab.com:acme/" + name + ".git", "sshKey": "deploy"}})
		if code != http.StatusCreated || out["sshKey"] != "deploy" {
			t.Fatalf("%s: %d %v", name, code, out)
		}
		var repo gitopsv1alpha1.Repository
		if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: name}, &repo); err != nil || repo.Spec.SecretRef.Name != "deploy-sshkey" {
			t.Fatalf("%s: %v %+v", name, err, repo.Spec.SecretRef)
		}
	}
	for url, key := range map[string]string{"https://gitlab.com/acme/x.git": "deploy", "git@gitlab.com:acme/x.git": "nothing"} {
		if code, _ := h.do(t, "POST", repos, admin, map[string]any{"name": "x", "spec": map[string]any{"url": url, "sshKey": key}}); code != http.StatusBadRequest {
			t.Errorf("%s with %s: %d", url, key, code)
		}
	}
	// Saving a repository again keeps its key.
	code, out = h.do(t, "PUT", repos+"/api", admin, map[string]any{"spec": map[string]any{"url": "git@gitlab.com:acme/api.git"}})
	if code != http.StatusOK || out["sshKey"] != "deploy" {
		t.Fatalf("update: %d %v", code, out)
	}

	// A new key reaches every repository at once.
	code, out = h.do(t, "PUT", keys+"/deploy", admin, map[string]any{"privateKey": newKey(t)})
	if code != http.StatusOK || len(out["repositories"].([]any)) != 2 {
		t.Fatalf("rotate: %d %v", code, out)
	}

	if code, out = h.do(t, "DELETE", keys+"/deploy", admin, nil); code != http.StatusConflict {
		t.Fatalf("a key in use stays: %d %v", code, out)
	}
	// Deleting a repository leaves the key that others use.
	h.do(t, "DELETE", repos+"/api", admin, nil)
	var secret corev1.Secret
	if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "deploy-sshkey"}, &secret); err != nil {
		t.Fatal(err)
	}
	h.do(t, "DELETE", repos+"/web", admin, nil)
	if code, out = h.do(t, "DELETE", keys+"/deploy", admin, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d %v", code, out)
	}
}
