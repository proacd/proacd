package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/controller"
)

const (
	// webhookSecretSuffix names the Secret that holds the secret a Git host signs its webhooks with.
	webhookSecretSuffix = "-webhook"
	keyWebhookSecret    = "secret"
	// webhookPathPrefix is where Git hosts send their events; the repository follows it as namespace/name.
	webhookPathPrefix = "/api/v1/webhooks/"
	// maxWebhookBody is the largest payload GitHub sends.
	maxWebhookBody = 25 << 20

	headerGitHubEvent     = "X-GitHub-Event"
	headerGitHubSignature = "X-Hub-Signature-256"
	headerGitLabEvent     = "X-Gitlab-Event"
	headerGitLabToken     = "X-Gitlab-Token"

	eventPush     = "push"
	eventPushHook = "Push Hook"
	eventTagHook  = "Tag Push Hook"
)

// webhookSecret returns the secret of the webhook of a repository, or "" when it has none.
func (s *Server) webhookSecret(ctx context.Context, repo *gitopsv1alpha1.Repository) (string, *corev1.Secret, error) {
	var secret corev1.Secret
	err := s.Client.Get(ctx, types.NamespacedName{Namespace: repo.Namespace, Name: repo.Name + webhookSecretSuffix}, &secret)
	switch {
	case apierrors.IsNotFound(err):
		return "", nil, nil
	case err != nil:
		return "", nil, err
	case !metav1.IsControlledBy(&secret, repo):
		return "", nil, nil
	}
	return string(secret.Data[keyWebhookSecret]), &secret, nil
}

// pushEvent says whether a delivery is a push (or a tag push) of the host, and whether it is only a test (ping).
// The host is told apart by its headers; the secret is checked before this is asked.
func pushEvent(h http.Header) (push, ping bool) {
	if ev := h.Get(headerGitHubEvent); ev != "" {
		return ev == eventPush, ev == "ping"
	}
	ev := h.Get(headerGitLabEvent)
	return ev == eventPushHook || ev == eventTagHook, false
}

// validSignature checks that the delivery was signed with the secret: by HMAC for GitHub, by the shared token for GitLab.
func validSignature(h http.Header, body []byte, secret string) bool {
	if secret == "" {
		return false
	}
	if sig := h.Get(headerGitHubSignature); sig != "" {
		want, ok := strings.CutPrefix(sig, "sha256=")
		if !ok {
			return false
		}
		got, err := hex.DecodeString(want)
		if err != nil {
			return false
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		return hmac.Equal(mac.Sum(nil), got)
	}
	if token := h.Get(headerGitLabToken); token != "" {
		return subtle.ConstantTimeCompare([]byte(token), []byte(secret)) == 1
	}
	return false
}

// receiveWebhook takes the events of a Git host. It needs no session: the signature is what authenticates it.
// A repository that does not exist and one that has no webhook answer the same, so nothing can be probed.
func (s *Server) receiveWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var repo gitopsv1alpha1.Repository
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, &repo); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, http.StatusNotFound, "not found")
		} else {
			writeError(w, http.StatusInternalServerError, "could not read the repository")
		}
		return
	}
	secret, _, err := s.webhookSecret(ctx, &repo)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the webhook")
		return
	}
	if secret == "" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "the payload is too large")
		return
	}
	if !validSignature(r.Header, body, secret) {
		writeError(w, http.StatusUnauthorized, "the signature is not valid for this webhook")
		return
	}
	push, ping := pushEvent(r.Header)
	switch {
	case ping:
		writeJSON(w, http.StatusOK, map[string]string{fieldStatus: "pong"})
		return
	case !push:
		writeJSON(w, http.StatusAccepted, map[string]string{fieldStatus: "ignored"})
		return
	}
	apps, pipes, err := s.refresh(ctx, repo.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not ask for the refresh")
		return
	}
	logf.FromContext(ctx).Info("Refreshed what uses Repository after a push", "repository", repo.Name, "applications", apps, "pipelines", pipes)
	writeJSON(w, http.StatusAccepted, map[string]any{fieldStatus: "refreshing", "applications": apps, "pipelines": pipes})
}

// refresh asks the controllers to look at Git now for everything that uses a repository.
func (s *Server) refresh(ctx context.Context, repository string) (apps, pipes int, err error) {
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	var appList gitopsv1alpha1.ApplicationList
	if err = s.Client.List(ctx, &appList); err != nil {
		return 0, 0, err
	}
	for i := range appList.Items {
		if a := &appList.Items[i]; a.Spec.Source.Uses(repository) {
			if err = s.annotate(ctx, a, stamp); err != nil {
				return apps, pipes, err
			}
			apps++
		}
	}
	var pipeList gitopsv1alpha1.PipelineList
	if err = s.Client.List(ctx, &pipeList); err != nil {
		return apps, 0, err
	}
	for i := range pipeList.Items {
		p := &pipeList.Items[i]
		if t := p.Spec.Templates; p.Spec.Repository == repository || (t != nil && t.Repository == repository) {
			if err = s.annotate(ctx, p, stamp); err != nil {
				return apps, pipes, err
			}
			pipes++
		}
	}
	return apps, pipes, nil
}

func (s *Server) annotate(ctx context.Context, obj client.Object, stamp string) error {
	orig := obj.DeepCopyObject().(client.Object)
	a := obj.GetAnnotations()
	if a == nil {
		a = map[string]string{}
	}
	a[controller.AnnotationRefresh] = stamp
	obj.SetAnnotations(a)
	return client.IgnoreNotFound(s.Client.Patch(ctx, obj, client.MergeFrom(orig)))
}

// webhookInfo is what an administrator gets when a webhook is made: the only time the secret is shown.
type webhookInfo struct {
	Path   string `json:"path"`
	Secret string `json:"secret"`
}

// createWebhook makes the webhook of a repository, or makes a new secret for the one it has.
func (s *Server) createWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "set the webhook of") {
		return
	}
	var repo gitopsv1alpha1.Repository
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, &repo); err != nil {
		notFoundOrFail(w, err)
		return
	}
	_, existing, err := s.webhookSecret(r.Context(), &repo)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the webhook")
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		writeError(w, http.StatusInternalServerError, "could not make a secret")
		return
	}
	secret := hex.EncodeToString(raw)
	data := map[string][]byte{keyWebhookSecret: []byte(secret)}
	if existing != nil {
		existing.Data = data
		err = s.Client.Update(r.Context(), existing)
	} else {
		obj := corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: repo.Name + webhookSecretSuffix, Namespace: repo.Namespace}, Data: data}
		if err = controllerutil.SetControllerReference(&repo, &obj, s.Client.Scheme()); err == nil {
			err = s.Client.Create(r.Context(), &obj)
		}
	}
	if err != nil {
		failed(w, err, "the webhook")
		return
	}
	s.audit(r, "Set the webhook of Repository", "repository", repo.Name)
	writeJSON(w, http.StatusCreated, webhookInfo{Path: webhookPathPrefix + repo.Namespace + "/" + repo.Name, Secret: secret})
}

func (s *Server) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "remove the webhook of") {
		return
	}
	var repo gitopsv1alpha1.Repository
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, &repo); err != nil {
		notFoundOrFail(w, err)
		return
	}
	_, secret, err := s.webhookSecret(r.Context(), &repo)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the webhook")
		return
	}
	if secret != nil {
		if err := s.Client.Delete(r.Context(), secret); client.IgnoreNotFound(err) != nil {
			failed(w, err, "the webhook")
			return
		}
	}
	s.audit(r, "Removed the webhook of Repository", "repository", repo.Name)
	w.WriteHeader(http.StatusNoContent)
}
