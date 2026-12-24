package controller

import (
	"context"
	"errors"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/imageupdate"
)

type fakeRegistry struct {
	tags []string
	err  error
}

func (f *fakeRegistry) Tags(context.Context, imageupdate.Source) ([]string, error) {
	return f.tags, f.err
}

func (f *fakeRegistry) Digest(_ context.Context, _ imageupdate.Source, tag string) (string, error) {
	return "sha256:" + tag, nil
}

var _ = Describe("Pipeline image updates", func() {
	ctx := context.Background()
	counter := 0

	// setup creates a project, its repository and a pipeline with one stage that watches one image.
	setup := func(allowed []string, mutate func(*gitopsv1alpha1.PipelineSpec)) (types.NamespacedName, *fakePromoter, *fakeRegistry, func() gitopsv1alpha1.ImageStatus) {
		counter++
		id := fmt.Sprintf("img%d", counter)
		repo := &fakePromoter{
			fakeFetcher: fakeFetcher{sha: "sha-1", files: map[string]string{releaseOf(id, "dev"): "# version\nimage:\n  tag: \"1.0.0\"\n"}},
			branches:    map[string]bool{},
		}
		registry := &fakeRegistry{tags: []string{"1.0.0", "1.1.0", "2.0.0", "latest"}}
		Expect(EnsureProjectNamespace(ctx, k8sClient, id)).To(Succeed())
		spec := gitopsv1alpha1.PipelineSpec{
			Project: id, Repository: id,
			Stages: []gitopsv1alpha1.Stage{{Name: "dev", Environment: id, Path: releaseOf(id, "dev")}},
			Images: []gitopsv1alpha1.ImageUpdate{{
				Name: "api", Repository: "ghcr.io/acme/api",
				Policy: gitopsv1alpha1.ImagePolicy{Semver: "^1.0.0"},
				Write:  gitopsv1alpha1.ImageWrite{Key: "image.tag"},
			}},
		}
		if mutate != nil {
			mutate(&spec)
		}
		key := types.NamespacedName{Name: id, Namespace: ProjectNamespace(id)}
		project := &gitopsv1alpha1.Project{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: "default"}, Spec: gitopsv1alpha1.ProjectSpec{AllowedImages: allowed}}
		repository := &gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: "default", Annotations: map[string]string{configrepo.Annotation: "true"}}, Spec: gitopsv1alpha1.RepositorySpec{URL: "https://example.com/r.git"}}
		environment := &gitopsv1alpha1.Environment{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: key.Namespace}, Spec: gitopsv1alpha1.EnvironmentSpec{Project: id, Cluster: "c", Namespace: id}}
		pipeline := &gitopsv1alpha1.Pipeline{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: key.Namespace}, Spec: spec}
		Expect(k8sClient.Create(ctx, project)).To(Succeed())
		Expect(k8sClient.Create(ctx, repository)).To(Succeed())
		Expect(k8sClient.Create(ctx, environment)).To(Succeed())
		Expect(k8sClient.Create(ctx, pipeline)).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, pipeline)
			_ = k8sClient.Delete(ctx, environment)
			_ = k8sClient.Delete(ctx, repository)
			_ = k8sClient.Delete(ctx, project)
		})

		now := time.Now()
		reconcile := func() gitopsv1alpha1.ImageStatus {
			now = now.Add(time.Hour)
			r := &PipelineReconciler{Client: k8sClient, Git: repo, Registry: registry, Now: func() time.Time { return now }}
			_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
			var p gitopsv1alpha1.Pipeline
			Expect(k8sClient.Get(ctx, key, &p)).To(Succeed())
			Expect(p.Status.Images).To(HaveLen(1))
			return p.Status.Images[0]
		}
		return key, repo, registry, reconcile
	}

	It("writes the newest accepted version, and does not write it again after a revert", func() {
		_, repo, registry, reconcile := setup([]string{"ghcr.io/acme/*"}, nil)

		st := reconcile()
		Expect(st.Message).To(BeEmpty())
		Expect(st.Latest).To(Equal("1.1.0"))
		Expect(st.Written).To(Equal("1.1.0"))
		Expect(repo.pushes).To(HaveLen(1))
		Expect(repo.pushes[0].Message).To(HavePrefix("Update api to 1.1.0 in dev\n"))
		Expect(repo.pushes[0].Message).To(ContainSubstring("Image: ghcr.io/acme/api:1.1.0@sha256:1.1.0"))
		Expect(repo.result[releaseOf(fmt.Sprintf("img%d", counter), "dev")]).To(Equal("# version\nimage:\n  tag: \"1.1.0\"\n"))

		// The fake repository still has 1.0.0, as after a revert.
		st = reconcile()
		Expect(st.Message).To(ContainSubstring("waiting for a newer tag"))
		Expect(repo.pushes).To(HaveLen(1))

		registry.tags = append(registry.tags, "1.2.0")
		Expect(reconcile().Written).To(Equal("1.2.0"))
		Expect(repo.pushes).To(HaveLen(2))
	})

	It("writes nothing for an image the project does not allow, or when it cannot be read", func() {
		_, repo, _, reconcile := setup(nil, nil)
		Expect(reconcile().Message).To(ContainSubstring("does not allow the image"))
		Expect(repo.pushes).To(BeEmpty())

		_, repo, registry, reconcile := setup([]string{"*"}, nil)
		registry.err = errors.New("unauthorized")
		Expect(reconcile().Message).To(ContainSubstring("unauthorized"))
		Expect(repo.pushes).To(BeEmpty())
	})

	It("writes nothing while the pipeline is paused, or with pull requests", func() {
		_, repo, _, reconcile := setup([]string{"*"}, func(s *gitopsv1alpha1.PipelineSpec) { s.Paused = true })
		Expect(reconcile().Message).To(ContainSubstring("paused"))
		Expect(repo.pushes).To(BeEmpty())

		_, repo, _, reconcile = setup([]string{"*"}, func(s *gitopsv1alpha1.PipelineSpec) { s.Strategy = "PullRequest" })
		Expect(reconcile().Message).To(ContainSubstring("not supported yet"))
		Expect(repo.pushes).To(BeEmpty())
	})
})
