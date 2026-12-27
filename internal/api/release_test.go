package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/controller"
	"github.com/proacd/proacd/internal/git"
	"github.com/proacd/proacd/internal/imageupdate"
)

const builtFrom = "0123456789abcdef0123456789abcdef01234567"

type fakeImages string

func (f fakeImages) Revision(context.Context, imageupdate.Source, string) (string, error) {
	return string(f), nil
}

func (f fakeImages) Digest(_ context.Context, _ imageupdate.Source, tag string) (string, error) {
	if tag == "missing" {
		return "", errors.New("not found")
	}
	return "sha256:" + strings.Repeat("a", 64), nil
}

type fakeTagger struct {
	tags []string
	fail bool
	made []string
}

func (f *fakeTagger) CreateTag(_ context.Context, _ git.Options, name, commit, _, _ string) error {
	if f.fail {
		return errors.New("the token may not push tags")
	}
	f.made = append(f.made, name+"@"+commit)
	return nil
}

func (f *fakeTagger) Tags(context.Context, git.Options) ([]string, error) { return f.tags, nil }

func TestApprovingCreatesTheTagFirst(t *testing.T) {
	h := newHub(t)
	admin := h.as(t, "admin")
	tagger := &fakeTagger{fail: true, tags: []string{"v1.9.0", "v1.10.0", "v2.0.0-rc.1", "nightly"}}
	h.s.Tagger, h.s.Images = tagger, fakeImages(builtFrom)

	stage := func(name string) gitopsv1alpha1.Stage {
		return gitopsv1alpha1.Stage{Name: name, Environment: "shop-dev", Path: "projects/shop/apps/web/" + name + "/release.yaml"}
	}
	prod := stage("prod")
	prod.Approval = &gitopsv1alpha1.Approval{Required: true}
	prod.CreateTag = &gitopsv1alpha1.StageTag{Repository: "shop-config", Image: "ghcr.io/acme/api"}
	p := &gitopsv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: shopNS},
		Spec:       gitopsv1alpha1.PipelineSpec{Project: "shop", Repository: "shop-config", Stages: []gitopsv1alpha1.Stage{stage("dev"), prod}},
		Status:     gitopsv1alpha1.PipelineStatus{Stages: []gitopsv1alpha1.StageStatus{{Name: "prod", Proposal: "p1"}}},
	}
	app := &gitopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "web-dev", Namespace: shopNS},
		Spec: gitopsv1alpha1.ApplicationSpec{
			Project: "shop", Destination: gitopsv1alpha1.ApplicationDestination{Cluster: "dev"},
			Source: gitopsv1alpha1.ApplicationSource{Values: &gitopsv1alpha1.ValuesSource{Repository: "shop-config", Path: "projects/shop/apps/web"}},
		},
		Status: gitopsv1alpha1.ApplicationStatus{Images: []string{"ghcr.io/acme/api:v1.2.0"}},
	}
	if err := h.s.Client.Create(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err := h.s.Client.Create(t.Context(), app); err != nil {
		t.Fatal(err)
	}

	var project gitopsv1alpha1.Project
	if err := h.s.Client.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "shop"}, &project); err != nil {
		t.Fatal(err)
	}
	project.Spec.AllowedImages = []string{"*"}
	if err := h.s.Client.Update(t.Context(), &project); err != nil {
		t.Fatal(err)
	}

	token := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "shop-token", Namespace: hubNS}, Data: map[string][]byte{"token": []byte("made-up")}}
	if err := h.s.Client.Create(t.Context(), token); err != nil {
		t.Fatal(err)
	}

	path := "/api/v1/namespaces/" + shopNS + "/pipelines/web/stages/prod/"
	approved := func() bool {
		var got gitopsv1alpha1.Pipeline
		if err := h.s.Client.Get(t.Context(), types.NamespacedName{Namespace: shopNS, Name: "web"}, &got); err != nil {
			t.Fatal(err)
		}
		return got.Annotations[controller.ApprovalAnnotationPrefix+"prod"] != ""
	}
	if _, out := h.do(t, "GET", path+"release", admin, nil); out["tag"] != "v1.2.0" || out["commit"] != builtFrom || out["latest"] != "v1.10.0" {
		t.Fatalf("plan: %v", out)
	}
	if code, out := h.do(t, "POST", path+"approve", admin, map[string]any{"proposal": "p1"}); code == http.StatusAccepted || approved() {
		t.Fatalf("no tag, no approval: %d %v", code, out)
	}
	tagger.fail = false
	code, out := h.do(t, "POST", path+"approve", admin, map[string]any{"proposal": "p1", "tag": "v2.0.0", "commit": builtFrom[:8]})
	if code != http.StatusAccepted || out["tag"] != "v2.0.0" || !approved() {
		t.Fatalf("approve: %d %v", code, out)
	}
	if len(tagger.made) != 1 || tagger.made[0] != "v2.0.0@"+builtFrom {
		t.Fatalf("tags: %v", tagger.made)
	}
}
