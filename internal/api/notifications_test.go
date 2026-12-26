package api

import (
	"net/http"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

func TestNotificationChannels(t *testing.T) {
	h := newHub(t)
	admin, owner := h.as(t, "admin"), h.as(t, "pam")
	channel := map[string]any{"name": "tg", "type": "telegram", "chatID": "-100", "projects": []string{"shop"}, "token": "made-up"}

	if code, _ := h.do(t, "POST", "/api/v1/notification-channels", owner, channel); code != http.StatusForbidden {
		t.Fatalf("only administrators of the hub add channels, got %d", code)
	}
	if code, out := h.do(t, "POST", "/api/v1/notification-channels", admin, channel); code != http.StatusCreated || out["token"] != nil {
		t.Fatalf("create: %d %v", code, out)
	}
	_, out := h.do(t, "GET", "/api/v1/notification-channels", owner, nil)
	if got := out["items"].([]any); len(got) != 1 || got[0].(map[string]any)["chatID"] != nil {
		t.Fatalf("a project sees the channel without its settings: %v", out)
	}

	path := "/api/v1/namespaces/" + hubNS + "/projects/shop/notifications"
	choose := func(token, name string) int {
		code, _ := h.do(t, "PUT", path, token, map[string]any{"notifications": []any{map[string]any{"channel": name, "events": []string{"approval"}}}})
		return code
	}
	if code := choose(h.as(t, "dana"), "tg"); code != http.StatusForbidden {
		t.Fatalf("a developer does not choose, got %d", code)
	}
	if code := choose(owner, "ghost"); code != http.StatusBadRequest {
		t.Fatalf("an unknown channel: %d", code)
	}
	if code := choose(owner, "tg"); code != http.StatusOK {
		t.Fatalf("choose: %d", code)
	}
	var project gitopsv1alpha1.Project
	if err := h.s.Client.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "shop"}, &project); err != nil {
		t.Fatal(err)
	}
	if len(project.Spec.Notifications) != 1 {
		t.Fatalf("saved: %+v", project.Spec.Notifications)
	}
}
