package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/controller"
)

func TestACIAnnouncesAVersion(t *testing.T) {
	h, remote := configHub(t)
	h.s.Images = fakeImages("")
	admin, owner, dev := h.as(t, "admin"), h.as(t, "pam"), h.as(t, "dana")
	h.do(t, "POST", configPath, admin, map[string]any{"url": "https://git.example.com/acme/config.git"})
	if code, out := h.do(t, "POST", configPath+"/applications", owner, newAPI("dev", "stg")); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	manage := "/api/v1/namespaces/" + shopNS + "/pipelines/api/deploy-webhook"
	if code, _ := h.do(t, "POST", manage, dev, nil); code != http.StatusForbidden {
		t.Fatalf("a developer: %d", code)
	}
	code, made := h.do(t, "POST", manage, owner, nil)
	if code != http.StatusCreated || !strings.HasPrefix(made["token"].(string), "proa_") || made["environment"] != "dev" {
		t.Fatalf("make: %d %v", code, made)
	}
	if _, out := h.do(t, "GET", manage, owner, nil); out["enabled"] != true || out["token"] != nil {
		t.Fatalf("the token is shown once: %v", out)
	}

	announce := func(path, token, body string) (int, string) {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		h.s.Handler().ServeHTTP(res, req)
		return res.Code, res.Body.String()
	}
	path, token := made["path"].(string), made["token"].(string)
	release := "projects/shop/apps/api/dev/release.yaml"
	before := remote.read(t, release)
	for name, c := range map[string]struct {
		path, token, body string
		want              int
	}{
		"a wrong token":        {path, "proa_nope", `{"tag":"abc1234"}`, http.StatusUnauthorized},
		"no such pipeline":     {path + "x", token, `{"tag":"abc1234"}`, http.StatusUnauthorized},
		"a session is no use":  {path, owner, `{"tag":"abc1234"}`, http.StatusUnauthorized},
		"no tag":               {path, token, `{}`, http.StatusBadRequest},
		"an image not there":   {path, token, `{"tag":"missing"}`, http.StatusBadRequest},
		"an image not watched": {path, token, `{"tag":"abc1234","image":"other"}`, http.StatusBadRequest},
	} {
		if code, out := announce(c.path, c.token, c.body); code != c.want {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
	if got := remote.read(t, release); got != before {
		t.Fatalf("nothing was to change: %q", got)
	}
	if code, out := announce(path, token, `{"tag":"abc1234","commit":"abc1234def"}`); code != http.StatusOK || !strings.Contains(out, `"written"`) {
		t.Fatalf("announce: %d %s", code, out)
	}
	if got := remote.read(t, release); !strings.Contains(got, "abc1234") {
		t.Fatalf("release = %q", got)
	}
	if got := remote.read(t, "projects/shop/apps/api/stg/release.yaml"); strings.Contains(got, "abc1234") {
		t.Fatalf("only the first stage is written: %q", got)
	}
	if code, out := announce(path, token, `{"tag":"abc1234"}`); code != http.StatusOK || !strings.Contains(out, `"unchanged"`) {
		t.Fatalf("again: %d %s", code, out)
	}
	var p gitopsv1alpha1.Pipeline
	if err := h.c.Get(t.Context(), client.ObjectKey{Namespace: shopNS, Name: "api"}, &p); err != nil {
		t.Fatal(err)
	}
	if len(deploysOf(&p)) != 1 || strings.Contains(p.Annotations[controller.DeployTokenAnnotation], token) {
		t.Fatalf("annotations = %v", p.Annotations)
	}
	if code, _ := h.do(t, "DELETE", manage, owner, nil); code != http.StatusNoContent {
		t.Fatalf("remove: %d", code)
	}
	if code, _ := announce(path, token, `{"tag":"abc9999"}`); code != http.StatusUnauthorized {
		t.Fatalf("a removed token: %d", code)
	}
}
