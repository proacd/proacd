package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/controller"
)

// deliver sends what a Git host would, with no session.
func (h *hub) deliver(t *testing.T, path string, headers map[string]string, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var sb strings.Builder
	buf := make([]byte, 512)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, sb.String()
}

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// webhookFixture is a hub with a repository, two applications and a pipeline, and the webhook of the repository.
type webhookFixture struct {
	h           *hub
	admin, dana string
	secret      string
	refreshed   func(name string) bool
}

const (
	hookRepoPath = "/api/v1/namespaces/" + hubNS + "/repositories/shop-config/webhook"
	hookPath     = "/api/v1/webhooks/" + hubNS + "/shop-config"
)

func newWebhookFixture(t *testing.T, withWebhook bool) *webhookFixture {
	t.Helper()
	f := &webhookFixture{h: newHub(t)}
	h := f.h
	f.admin, f.dana = h.as(t, "admin"), h.as(t, "dana")
	ctx := t.Context()
	for _, obj := range []client.Object{
		&gitopsv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: "mine", Namespace: shopNS}, Spec: gitopsv1alpha1.ApplicationSpec{Project: "shop", Source: gitopsv1alpha1.ApplicationSource{Repository: "shop-config"}}},
		&gitopsv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: "others", Namespace: shopNS}, Spec: gitopsv1alpha1.ApplicationSpec{Project: "shop", Source: gitopsv1alpha1.ApplicationSource{Repository: "other-config"}}},
		&gitopsv1alpha1.Pipeline{ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: shopNS}, Spec: gitopsv1alpha1.PipelineSpec{Project: "shop", Repository: "shop-config"}},
	} {
		if err := h.c.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	f.refreshed = func(name string) bool {
		var a gitopsv1alpha1.Application
		if err := h.c.Get(ctx, types.NamespacedName{Namespace: shopNS, Name: name}, &a); err != nil {
			t.Fatal(err)
		}
		return a.Annotations[controller.AnnotationRefresh] != ""
	}
	if withWebhook {
		code, out := h.do(t, "POST", hookRepoPath, f.admin, nil)
		f.secret, _ = out["secret"].(string)
		if code != http.StatusCreated || len(f.secret) < 32 || out["path"] != hookPath {
			t.Fatalf("create: %d %v", code, out)
		}
	}
	return f
}

func TestWebhookIsMadeByAdministratorsOnly(t *testing.T) {
	f := newWebhookFixture(t, false)
	h := f.h
	if code, _ := h.deliver(t, hookPath, map[string]string{headerGitLabEvent: eventPushHook, headerGitLabToken: "x"}, "{}"); code != http.StatusNotFound {
		t.Errorf("no webhook: status = %d", code)
	}
	if code, _ := h.deliver(t, "/api/v1/webhooks/"+hubNS+"/nope", nil, "{}"); code != http.StatusNotFound {
		t.Errorf("unknown repository: status = %d", code)
	}
	if code, _ := h.do(t, "POST", hookRepoPath, f.dana, nil); code != http.StatusForbidden {
		t.Errorf("developer: status = %d", code)
	}
	if code, _ := h.do(t, "POST", hookRepoPath, f.admin, nil); code != http.StatusCreated {
		t.Fatalf("admin: status = %d", code)
	}
	_, out := h.do(t, "GET", "/api/v1/repositories", f.admin, nil)
	told := false
	for _, it := range out["items"].([]any) {
		if m := it.(map[string]any); m["name"] == "shop-config" {
			told, _ = m["webhook"].(bool)
		}
	}
	if !told {
		t.Error("the administrator is not told")
	}
}

func TestWebhookReplacedAndRemoved(t *testing.T) {
	f := newWebhookFixture(t, true)
	h := f.h
	_, out := h.do(t, "POST", hookRepoPath, f.admin, nil)
	if fresh, _ := out["secret"].(string); fresh == f.secret {
		t.Fatal("same secret")
	}
	if code, _ := h.deliver(t, hookPath, map[string]string{headerGitLabEvent: eventPushHook, headerGitLabToken: f.secret}, "{}"); code != http.StatusUnauthorized {
		t.Errorf("old secret: status = %d", code)
	}
	if code, _ := h.do(t, "DELETE", hookRepoPath, f.admin, nil); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if code, _ := h.deliver(t, hookPath, map[string]string{headerGitLabEvent: eventPushHook, headerGitLabToken: f.secret}, "{}"); code != http.StatusNotFound {
		t.Errorf("removed: status = %d", code)
	}
}

func TestWebhookRefreshesWhatUsesTheRepository(t *testing.T) {
	f := newWebhookFixture(t, true)
	h, secret, refreshed, ctx := f.h, f.secret, f.refreshed, t.Context()

	t.Run("a wrong signature or token is refused and refreshes nothing", func(t *testing.T) {
		body := `{"ref":"refs/heads/main"}`
		for name, headers := range map[string]map[string]string{
			"github, wrong secret": {headerGitHubEvent: eventPush, headerGitHubSignature: sign("other", body)},
			"github, no prefix":    {headerGitHubEvent: eventPush, headerGitHubSignature: strings.TrimPrefix(sign(secret, body), "sha256=")},
			"gitlab, wrong token":  {headerGitLabEvent: eventPushHook, headerGitLabToken: "other"},
			"nothing":              {headerGitHubEvent: eventPush},
		} {
			if code, _ := h.deliver(t, hookPath, headers, body); code != http.StatusUnauthorized {
				t.Errorf("%s: status = %d", name, code)
			}
		}
		if refreshed("mine") {
			t.Error("refreshed by a delivery that was refused")
		}
	})

	t.Run("a ping answers and other events are ignored, refreshing nothing", func(t *testing.T) {
		body := `{}`
		if code, _ := h.deliver(t, hookPath, map[string]string{headerGitHubEvent: "ping", headerGitHubSignature: sign(secret, body)}, body); code != http.StatusOK {
			t.Errorf("ping: status = %d", code)
		}
		if code, _ := h.deliver(t, hookPath, map[string]string{headerGitHubEvent: "issues", headerGitHubSignature: sign(secret, body)}, body); code != http.StatusAccepted {
			t.Errorf("issues: status = %d", code)
		}
		if refreshed("mine") {
			t.Error("refreshed by an event that is not a push")
		}
	})

	t.Run("a signed GitHub push refreshes the applications and pipelines of the repository", func(t *testing.T) {
		body := `{"ref":"refs/heads/main"}`
		code, out := h.deliver(t, hookPath, map[string]string{headerGitHubEvent: eventPush, headerGitHubSignature: sign(secret, body)}, body)
		if code != http.StatusAccepted || !strings.Contains(out, `"applications":1`) || !strings.Contains(out, `"pipelines":1`) {
			t.Fatalf("status = %d, %s", code, out)
		}
		if !refreshed("mine") || refreshed("others") {
			t.Errorf("mine = %v, others = %v", refreshed("mine"), refreshed("others"))
		}
		var p gitopsv1alpha1.Pipeline
		_ = h.c.Get(ctx, types.NamespacedName{Namespace: shopNS, Name: "p"}, &p)
		if p.Annotations[controller.AnnotationRefresh] == "" {
			t.Error("the pipeline was not refreshed")
		}
	})

	t.Run("a GitLab push works with the token and changes the stamp", func(t *testing.T) {
		var a gitopsv1alpha1.Application
		_ = h.c.Get(ctx, types.NamespacedName{Namespace: shopNS, Name: "mine"}, &a)
		before := a.Annotations[controller.AnnotationRefresh]
		if code, _ := h.deliver(t, hookPath, map[string]string{headerGitLabEvent: eventPushHook, headerGitLabToken: secret}, "{}"); code != http.StatusAccepted {
			t.Fatalf("status = %d", code)
		}
		_ = h.c.Get(ctx, types.NamespacedName{Namespace: shopNS, Name: "mine"}, &a)
		if a.Annotations[controller.AnnotationRefresh] == before {
			t.Error("the stamp did not change, so the controller would not wake")
		}
	})
}
