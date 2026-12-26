package api

import (
	"net/http"
	"strings"
	"testing"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestAddingAClusterAndItsAgent(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	body := map[string]any{"name": "eu-west", "displayName": "Europe"}

	// Only an administrator adds clusters or reads what joins one.
	if code, _ := h.do(t, "POST", "/api/v1/clusters", h.as(t, "pam"), body); code != http.StatusForbidden {
		t.Fatalf("a project administrator created a cluster: %d", code)
	}
	if code, _ := h.do(t, "GET", "/api/v1/clusters/dev/agent", h.as(t, "pam"), nil); code != http.StatusForbidden {
		t.Fatalf("a project administrator read a token: %d", code)
	}
	if code, out := h.do(t, "POST", "/api/v1/clusters", admin, body); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", "/api/v1/clusters", admin, body); code != http.StatusConflict {
		t.Fatalf("the name is taken: %d", code)
	}
	if code, _ := h.do(t, "POST", "/api/v1/clusters", admin, map[string]any{"name": "in-cluster"}); code != http.StatusBadRequest {
		t.Fatalf("in-cluster is the hub: %d", code)
	}

	// Without an address there is no manifest to give yet.
	path := "/api/v1/clusters/eu-west/agent"
	if code, out := h.do(t, "GET", path, admin, nil); code != http.StatusOK || out["manifest"] != nil {
		t.Fatalf("no address: %d %v", code, out)
	}
	// Until the controller has made the token, it is not ready.
	at := path + "?hubURL=https://agents.acme.dev/"
	if code, out := h.do(t, "GET", at, admin, nil); code != http.StatusOK || out["ready"] != false {
		t.Fatalf("no token yet: %d %v", code, out)
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "eu-west-agent-token", Namespace: hubNS}, Data: map[string][]byte{"token": []byte("s3cr3t")}}
	if err := h.c.Create(t.Context(), secret); err != nil {
		t.Fatal(err)
	}
	h.s.AgentImage = "registry.acme.dev/agent:1.0.0"
	h.s.AgentChartVersion = "1.5.0"
	code, out := h.do(t, "GET", at, admin, nil)
	manifest, _ := out["manifest"].(string)
	if code != http.StatusOK || out["ready"] != true || out["token"] != "s3cr3t" {
		t.Fatalf("ready: %d %v", code, out)
	}
	for _, want := range []string{
		"image: registry.acme.dev/agent:1.0.0", "--hub-url=https://agents.acme.dev/connect",
		"--namespace=" + hubNS, "--cluster=eu-west", `token: "s3cr3t"`, "name: proacd-agent-token",
	} {
		if !strings.Contains(manifest, want) {
			t.Errorf("the manifest misses %q", want)
		}
	}
	// An address that would break out of the manifest is refused.
	if code, _ := h.do(t, "GET", path+"?hubURL=https://a.dev%0A-%20evil", admin, nil); code != http.StatusBadRequest {
		t.Fatalf("bad address: %d", code)
	}
}

func TestHelmCommandOfTheAgent(t *testing.T) {
	cluster := &gitopsv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "eu-west", Namespace: hubNS}}
	s := &Server{AgentImage: "registry.acme.dev:5000/agent:1.0.0", AgentChartVersion: "1.5.0"}
	got := s.helmCommand(cluster, "https://agents.acme.dev/connect", "s3cr3t")
	for _, want := range []string{
		"oci://ghcr.io/proacd/charts/proacd-agent --version 1.5.0", `hubURL: "https://agents.acme.dev/connect"`,
		`cluster: "eu-west"`, `token: "s3cr3t"`, `repository: "registry.acme.dev:5000/agent"`, `tag: "1.0.0"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the command is missing %q:\n%s", want, got)
		}
	}
	if first, _, _ := strings.Cut(got, "<<'EOF'"); strings.Contains(first, "s3cr3t") {
		t.Error("the token must not be in the arguments of helm")
	}
}
