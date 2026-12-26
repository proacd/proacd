package api

import (
	"net/http"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/proacd/proacd/internal/imageupdate"
)

func TestRegistries(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	body := map[string]any{"name": "gitlab", "host": "Registry.GitLab.com", "projects": []string{"shop"}, "username": "deploy", "password": "s3cr3t"}

	if code, _ := h.do(t, "POST", "/api/v1/registries", h.as(t, "pam"), body); code != http.StatusForbidden {
		t.Fatalf("only administrators of the hub register registries, got %d", code)
	}
	if code, out := h.do(t, "POST", "/api/v1/registries", admin, body); code != http.StatusCreated || out["host"] != "registry.gitlab.com" {
		t.Fatalf("create: %d %v", code, out)
	}
	var secret corev1.Secret
	if err := h.s.Client.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "gitlab-registry-credential"}, &secret); err != nil {
		t.Fatal(err)
	}
	cred, err := imageupdate.CredentialFor(secret.Data[corev1.DockerConfigJsonKey], "registry.gitlab.com")
	if err != nil || cred.Password != "s3cr3t" {
		t.Fatalf("credential: %+v %v", cred.Username, err)
	}
	_, out := h.do(t, "GET", "/api/v1/registries", admin, nil)
	if got := out["items"].([]any); len(got) != 1 || strings.Contains(got[0].(map[string]any)["name"].(string), "s3cr3t") {
		t.Fatalf("list: %v", out)
	}

	moved := map[string]any{"host": "evil.example", "projects": []string{"shop"}}
	if code, _ := h.do(t, "PUT", "/api/v1/registries/gitlab", admin, moved); code != http.StatusBadRequest {
		t.Fatalf("a saved token must not follow a new address, got %d", code)
	}
	if code, _ := h.do(t, "DELETE", "/api/v1/registries/gitlab", admin, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
}
