package notify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

func TestWatcherTellsOnlyWhatChanged(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = append(got, body["text"].(string))
	}))
	defer server.Close()

	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = gitopsv1alpha1.AddToScheme(scheme)
	app := &gitopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "proj-shop"},
		Spec:       gitopsv1alpha1.ApplicationSpec{Project: "shop"},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(app, &gitopsv1alpha1.NotificationChannel{}).WithObjects(
		app,
		&gitopsv1alpha1.Project{
			ObjectMeta: metav1.ObjectMeta{Name: "shop", Namespace: "hub"},
			Spec:       gitopsv1alpha1.ProjectSpec{Notifications: []gitopsv1alpha1.ProjectNotification{{Channel: "tg", Events: []string{gitopsv1alpha1.EventFailure}}}},
		},
		&gitopsv1alpha1.NotificationChannel{
			ObjectMeta: metav1.ObjectMeta{Name: "tg", Namespace: "hub"},
			Spec:       gitopsv1alpha1.NotificationChannelSpec{Type: gitopsv1alpha1.ChannelTelegram, ChatID: "1", Projects: []string{"shop"}, SecretRef: gitopsv1alpha1.SecretReference{Name: "tg"}},
		},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "tg", Namespace: "hub"}, Data: map[string][]byte{SecretKey: []byte("made-up")}},
	).Build()
	sender := NewSender()
	sender.TelegramAPI = server.URL
	w := &Watcher{Client: c, Sender: sender, Namespace: "hub", URL: "https://proacd.example"}

	look := func(health string) {
		t.Helper()
		if err := c.Get(t.Context(), client.ObjectKeyFromObject(app), app); err != nil {
			t.Fatal(err)
		}
		app.Status.HealthStatus, app.Status.SyncStatus = health, "Synced"
		app.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Reconciled", LastTransitionTime: metav1.Now()}}
		if err := c.Status().Update(t.Context(), app); err != nil {
			t.Fatal(err)
		}
		if err := w.Look(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	look("Healthy")  // the first look only remembers
	look("Degraded") // one bad moment is not news
	look("Degraded")
	look("Degraded")
	look("Progressing")
	look("Healthy")
	if len(got) != 2 || !strings.Contains(got[0], "<code>web</code> is failing") || !strings.Contains(got[1], "healthy again") ||
		!strings.Contains(got[0], "https://proacd.example/applications/proj-shop/web") {
		t.Fatalf("messages: %q", got)
	}
}

func TestEachServiceShowsNamesAsCode(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}))
	defer server.Close()
	s := NewSender()
	s.TelegramAPI, s.ResendAPI = server.URL, server.URL
	m := Event{
		Kind: Deployed, Name: "api", Version: "54088e43", Project: "shop", Cluster: "prod", Namespace: "web",
		Detail: "a <b> detail",
	}.Message("pt-BR", "")
	send := func(kind string) {
		t.Helper()
		if err := s.Send(t.Context(), gitopsv1alpha1.NotificationChannelSpec{Type: kind}, "made-up", m); err != nil {
			t.Fatal(err)
		}
	}
	const plain = "🚀 api está rodando 54088e43\nProjeto: shop\nCluster: prod\nNamespace: web\na <b> detail"

	send(gitopsv1alpha1.ChannelTelegram)
	want := "🚀 <code>api</code> está rodando <code>54088e43</code>\nProjeto: <code>shop</code>\n" +
		"Cluster: <code>prod</code>\nNamespace: <code>web</code>\na &lt;b&gt; detail"
	if body["text"] != want || body["parse_mode"] != "HTML" {
		t.Fatalf("telegram: %q", body)
	}
	send(gitopsv1alpha1.ChannelEmail)
	if body["text"] != plain || body["subject"] != "🚀 api está rodando 54088e43" ||
		body["html"] != strings.ReplaceAll(want, "\n", "<br>") {
		t.Fatalf("email: %q", body)
	}
	if got := backticks.Replace(m.Title); got != "🚀 `api` está rodando `54088e43`" {
		t.Fatalf("slack: %q", got)
	}
}

func TestSendNeverRepeatsTheTokenInAnError(t *testing.T) {
	s := NewSender()
	s.TelegramAPI = "http://127.0.0.1:1"
	err := s.Send(t.Context(), gitopsv1alpha1.NotificationChannelSpec{Type: gitopsv1alpha1.ChannelTelegram}, "made-up-token", Message{Title: "x"})
	if err == nil || strings.Contains(err.Error(), "made-up-token") {
		t.Fatalf("error: %v", err)
	}
	slack := gitopsv1alpha1.NotificationChannelSpec{Type: gitopsv1alpha1.ChannelSlack}
	if err := s.Send(t.Context(), slack, "https://evil.example/hook", Message{}); err == nil {
		t.Fatal("only webhooks of Slack are called")
	}
}
