/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/forge"
	"github.com/proacd/proacd/internal/git"
)

// fakeForge stands in for GitHub and GitLab.
type fakeForge struct {
	err     error
	state   string
	created []forge.New
	options forge.Options
}

func (f *fakeForge) factory(o forge.Options) (forge.Client, error) {
	f.options = o
	return f, nil
}

func (f *fakeForge) Find(_ context.Context, _ string) (*forge.PullRequest, error) {
	if f.err != nil {
		return nil, f.err
	}
	if len(f.created) == 0 {
		return nil, nil
	}
	state := f.state
	if state == "" {
		state = forge.StateOpen
	}
	return &forge.PullRequest{URL: "https://git.example/mr/1", State: state}, nil
}

func (f *fakeForge) Create(_ context.Context, in forge.New) (*forge.PullRequest, error) {
	f.created = append(f.created, in)
	return &forge.PullRequest{URL: "https://git.example/mr/1", State: forge.StateOpen}, nil
}

// fakePromoter serves a fixed set of files and records what would be pushed.
type fakePromoter struct {
	fakeFetcher
	branches map[string]bool
	pushes   []git.CommitOptions
	result   map[string]string // file content after the last push, by relative path
}

func (f *fakePromoter) BranchExists(_ context.Context, _ git.Options, branch string) (bool, error) {
	return f.branches[branch], nil
}

func (f *fakePromoter) CommitAndPush(ctx context.Context, o git.Options, co git.CommitOptions, edit func(string) error) (string, error) {
	dir, err := os.MkdirTemp("", "fake-promoter-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if _, err := f.Fetch(ctx, o, co.BaseBranch, dir); err != nil {
		return "", err
	}
	if err := edit(dir); err != nil {
		return "", err
	}
	f.pushes = append(f.pushes, co)
	f.result = map[string]string{}
	for name := range f.files {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", err
		}
		f.result[name] = string(b)
	}
	if co.PushBranch != co.BaseBranch {
		f.branches[co.PushBranch] = true
	}
	return "pushed-sha-1234567", nil
}

var _ = Describe("Pipeline Controller", func() {
	ctx := context.Background()
	counter := 0

	type env struct {
		id    string
		git   *fakePromoter
		pipe  types.NamespacedName
		forge *fakeForge
		now   func() time.Time
	}

	image := func(tag string) string { return "tag: " + tag + "\n" }

	// setup creates a repository and three environments (dev, stg, prod), each
	// with one application, and returns the helpers of one test.
	setup := func() *env {
		counter++
		e := &env{id: fmt.Sprintf("pl%d", counter)}
		e.git = &fakePromoter{
			fakeFetcher: fakeFetcher{sha: "sha-1", files: map[string]string{
				"envs/dev/image.yaml":  image("v2"),
				"envs/dev/extra.yaml":  "ignored: true\n",
				"envs/stg/image.yaml":  image("v1"),
				"envs/stg/extra.yaml":  "replicas: 3\n",
				"envs/prod/image.yaml": image("v1"),
			}},
			branches: map[string]bool{},
		}

		create := func(obj client.Object) {
			Expect(k8sClient.Create(ctx, obj)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, obj) })
		}
		Expect(EnsureProjectNamespace(ctx, k8sClient, e.id)).To(Succeed())
		create(&gitopsv1alpha1.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: e.id, Namespace: "default"},
			Spec:       gitopsv1alpha1.RepositorySpec{URL: "https://example.com/r.git"},
		})
		for _, stage := range []string{"dev", "stg", "prod"} {
			create(&gitopsv1alpha1.Environment{
				ObjectMeta: metav1.ObjectMeta{Name: e.id + "-" + stage, Namespace: ProjectNamespace(e.id)},
				Spec: gitopsv1alpha1.EnvironmentSpec{
					Project: e.id, Cluster: "c", Namespace: e.id + "-" + stage,
				},
			})
		}
		return e
	}

	// app creates an application in a stage with the given status.
	app := func(e *env, stage, sync, health, revision string) {
		a := &gitopsv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: e.id + "-" + stage, Namespace: ProjectNamespace(e.id)},
			Spec: gitopsv1alpha1.ApplicationSpec{
				Project:     e.id,
				Source:      gitopsv1alpha1.ApplicationSource{Repository: e.id},
				Destination: gitopsv1alpha1.ApplicationDestination{Cluster: "c", Namespace: e.id + "-" + stage},
			},
		}
		Expect(k8sClient.Create(ctx, a)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, a) })
		a.Status = gitopsv1alpha1.ApplicationStatus{SyncStatus: sync, HealthStatus: health, Revision: revision}
		Expect(k8sClient.Status().Update(ctx, a)).To(Succeed())
	}

	healthyAll := func(e *env, rev string) {
		for _, s := range []string{"dev", "stg", "prod"} {
			app(e, s, "Synced", "Healthy", rev)
		}
	}

	pipeline := func(e *env, mutate func(*gitopsv1alpha1.Pipeline)) {
		p := &gitopsv1alpha1.Pipeline{
			ObjectMeta: metav1.ObjectMeta{Name: e.id, Namespace: ProjectNamespace(e.id)},
			Spec: gitopsv1alpha1.PipelineSpec{
				Project:    e.id,
				Repository: e.id,
				Files:      []string{"image.yaml"},
				Stages: []gitopsv1alpha1.Stage{
					{Name: "dev", Environment: e.id + "-dev", Path: "envs/dev", RequireHealthy: true},
					{Name: "stg", Environment: e.id + "-stg", Path: "envs/stg", RequireHealthy: true},
					{Name: "prod", Environment: e.id + "-prod", Path: "envs/prod", RequireHealthy: true},
				},
			},
		}
		if mutate != nil {
			mutate(p)
		}
		Expect(k8sClient.Create(ctx, p)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, p) })
		e.pipe = types.NamespacedName{Name: e.id, Namespace: ProjectNamespace(e.id)}
	}

	reconcilePipeline := func(e *env) *gitopsv1alpha1.Pipeline {
		r := &PipelineReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Git: e.git}
		if e.forge != nil {
			r.Forge = e.forge.factory
		}
		r.Now = e.now
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: e.pipe})
		Expect(err).NotTo(HaveOccurred())
		got := &gitopsv1alpha1.Pipeline{}
		Expect(k8sClient.Get(ctx, e.pipe, got)).To(Succeed())
		return got
	}

	stage := func(p *gitopsv1alpha1.Pipeline, name string) gitopsv1alpha1.StageStatus {
		for _, s := range p.Status.Stages {
			if s.Name == name {
				return s
			}
		}
		Fail("stage " + name + " not in status")
		return gitopsv1alpha1.StageStatus{}
	}

	It("promotes the selected files to the next stage once the previous one is healthy", func() {
		e := setup()
		healthyAll(e, "sha-1")
		pipeline(e, nil)

		p := reconcilePipeline(e)

		Expect(e.git.pushes).To(HaveLen(1))
		Expect(e.git.pushes[0].BaseBranch).To(Equal("main"))
		Expect(e.git.pushes[0].PushBranch).To(Equal("main"))
		Expect(e.git.pushes[0].Message).To(ContainSubstring("Promote " + e.id + " from dev to stg"))
		Expect(e.git.result["envs/stg/image.yaml"]).To(Equal(image("v2")))
		Expect(e.git.result["envs/stg/extra.yaml"]).To(Equal("replicas: 3\n"), "files outside the pattern must stay")

		Expect(stage(p, "dev").Phase).To(Equal(PhaseHealthy))
		stg := stage(p, "stg")
		Expect(stg.Phase).To(Equal(PhasePromoting))
		Expect(stg.Message).To(ContainSubstring("Promoted image.yaml from stage \"dev\""))
		Expect(stage(p, "prod").Message).To(ContainSubstring("Up to date"))
		Expect(meta.IsStatusConditionTrue(p.Status.Conditions, ConditionReady)).To(BeTrue())
	})

	It("promotes a whole file per stage with the File layout, as Helm values files do", func() {
		e := setup()
		e.git.files = map[string]string{
			"charts/app/values-dev.yaml":  image("v2"),
			"charts/app/values-stg.yaml":  image("v1"),
			"charts/app/values-prod.yaml": image("v1"),
			"charts/app/Chart.yaml":       "name: app\n",
		}
		healthyAll(e, "sha-1")
		pipeline(e, func(p *gitopsv1alpha1.Pipeline) {
			p.Spec.Layout = "File"
			p.Spec.Files = nil
			for i := range p.Spec.Stages {
				p.Spec.Stages[i].Path = "charts/app/values-" + p.Spec.Stages[i].Name + ".yaml"
			}
		})

		p := reconcilePipeline(e)

		Expect(e.git.result["charts/app/values-stg.yaml"]).To(Equal(image("v2")))
		Expect(e.git.result["charts/app/Chart.yaml"]).To(Equal("name: app\n"), "the rest of the chart stays")
		Expect(stage(p, "stg").Message).To(ContainSubstring("Promoted charts/app/values-stg.yaml from stage \"dev\""))
	})

	It("does nothing when the environments are already in sync", func() {
		e := setup()
		e.git.files["envs/stg/image.yaml"] = image("v2")
		e.git.files["envs/prod/image.yaml"] = image("v2")
		healthyAll(e, "sha-1")
		pipeline(e, nil)

		p := reconcilePipeline(e)
		Expect(e.git.pushes).To(BeEmpty())
		Expect(stage(p, "stg").Phase).To(Equal(PhaseHealthy))
		Expect(stage(p, "stg").Message).To(ContainSubstring("Up to date"))
	})

	It("waits while the previous stage is not healthy", func() {
		e := setup()
		app(e, "dev", "Synced", "Progressing", "sha-1")
		app(e, "stg", "Synced", "Healthy", "sha-1")
		app(e, "prod", "Synced", "Healthy", "sha-1")
		pipeline(e, nil)

		p := reconcilePipeline(e)
		Expect(e.git.pushes).To(BeEmpty())
		Expect(stage(p, "stg").Message).To(Equal(`Waiting for stage "dev" to be healthy`))
	})

	It("waits until the previous stage runs the latest commit", func() {
		e := setup()
		app(e, "dev", "Synced", "Healthy", "older-sha")
		app(e, "stg", "Synced", "Healthy", "sha-1")
		app(e, "prod", "Synced", "Healthy", "sha-1")
		pipeline(e, nil)

		p := reconcilePipeline(e)
		Expect(e.git.pushes).To(BeEmpty())
		Expect(stage(p, "stg").Message).To(ContainSubstring(`Waiting for stage "dev" to deploy sha-1`))
	})

	It("counts a commit that changed nothing of the previous stage as running it", func() {
		e := setup()
		app(e, "dev", "Synced", "Healthy", "older-sha")
		app(e, "stg", "Synced", "Healthy", "sha-1")
		app(e, "prod", "Synced", "Healthy", "sha-1")
		var dev gitopsv1alpha1.Application
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ProjectNamespace(e.id), Name: e.id + "-dev"}, &dev)).To(Succeed())
		dev.Status.SourceRevision = "sha-1"
		Expect(k8sClient.Status().Update(ctx, &dev)).To(Succeed())
		pipeline(e, nil)

		reconcilePipeline(e)
		Expect(e.git.pushes).To(HaveLen(1))
	})

	It("promotes one service of the configuration repository, whatever else shares its environments", func() {
		e := setup()
		var repo gitopsv1alpha1.Repository
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: HubNamespace, Name: e.id}, &repo)).To(Succeed())
		repo.Annotations = map[string]string{configrepo.Annotation: "true"}
		Expect(k8sClient.Update(ctx, &repo)).To(Succeed())
		dir := "projects/" + e.id + "/apps/api"
		e.git.files = map[string]string{
			dir + "/dev/release.yaml": image("v2"), dir + "/stg/release.yaml": image("v1"), dir + "/prod/release.yaml": image("v1"),
		}
		healthyAll(e, "sha-1")
		for _, s := range []string{"dev", "stg", "prod"} {
			var a gitopsv1alpha1.Application
			Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ProjectNamespace(e.id), Name: e.id + "-" + s}, &a)).To(Succeed())
			a.Spec.Source.Path = dir
			Expect(k8sClient.Update(ctx, &a)).To(Succeed())
		}
		// Another service of the same environment, broken and on another commit.
		other := &gitopsv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: "other-dev", Namespace: ProjectNamespace(e.id)},
			Spec: gitopsv1alpha1.ApplicationSpec{
				Project: e.id, Source: gitopsv1alpha1.ApplicationSource{Repository: e.id, Path: "projects/" + e.id + "/apps/other"},
				Destination: gitopsv1alpha1.ApplicationDestination{Cluster: "c", Namespace: e.id + "-dev"},
			},
		}
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, other) })
		pipeline(e, func(p *gitopsv1alpha1.Pipeline) {
			p.Spec.Layout, p.Spec.Files = "File", nil
			for i := range p.Spec.Stages {
				p.Spec.Stages[i].Path = dir + "/" + p.Spec.Stages[i].Name + "/release.yaml"
			}
		})

		p := reconcilePipeline(e)
		Expect(e.git.result[dir+"/stg/release.yaml"]).To(Equal(image("v2")), stage(p, "stg").Message)
	})

	Context("with a promoteAfter time", func() {
		start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
		withWait := func(p *gitopsv1alpha1.Pipeline) {
			p.Spec.Stages[1].PromoteAfter = &metav1.Duration{Duration: 72 * time.Hour}
		}
		at := func(e *env, t time.Time) { e.now = func() time.Time { return t } }

		It("holds the change for the time, then promotes it", func() {
			e := setup()
			healthyAll(e, "sha-1")
			pipeline(e, withWait)

			at(e, start)
			p := reconcilePipeline(e)
			Expect(e.git.pushes).To(BeEmpty())
			stg := stage(p, "stg")
			Expect(stg.Phase).To(Equal(PhaseScheduled))
			Expect(stg.PromoteAt.Time).To(BeTemporally("==", start.Add(72*time.Hour)))
			Expect(stg.WaitingSince.Time).To(BeTemporally("==", start))

			By("two days later, the wait goes on from the same start")
			at(e, start.Add(48*time.Hour))
			p = reconcilePipeline(e)
			Expect(e.git.pushes).To(BeEmpty())
			Expect(stage(p, "stg").WaitingSince.Time).To(BeTemporally("==", start))

			By("after three days it is promoted")
			at(e, start.Add(72*time.Hour))
			p = reconcilePipeline(e)
			Expect(e.git.pushes).To(HaveLen(1))
			Expect(stage(p, "stg").Phase).To(Equal(PhasePromoting))
		})

		It("starts again when the change is replaced", func() {
			e := setup()
			healthyAll(e, "sha-1")
			pipeline(e, withWait)
			at(e, start)
			first := stage(reconcilePipeline(e), "stg").Proposal

			e.git.files["envs/dev/image.yaml"] = image("v3")
			at(e, start.Add(48*time.Hour))
			stg := stage(reconcilePipeline(e), "stg")
			Expect(stg.Proposal).NotTo(Equal(first))
			Expect(stg.WaitingSince.Time).To(BeTemporally("==", start.Add(48*time.Hour)))
			Expect(stg.PromoteAt.Time).To(BeTemporally("==", start.Add(120*time.Hour)))
		})

		It("starts again when the previous stage stops being healthy", func() {
			e := setup()
			app(e, "dev", "Synced", "Healthy", "sha-1")
			app(e, "stg", "Synced", "Healthy", "sha-1")
			app(e, "prod", "Synced", "Healthy", "sha-1")
			pipeline(e, withWait)
			at(e, start)
			Expect(stage(reconcilePipeline(e), "stg").WaitingSince).NotTo(BeNil())

			dev := &gitopsv1alpha1.Application{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ProjectNamespace(e.id), Name: e.id + "-dev"}, dev)).To(Succeed())
			dev.Status.HealthStatus = "Degraded"
			Expect(k8sClient.Status().Update(ctx, dev)).To(Succeed())
			at(e, start.Add(24*time.Hour))
			Expect(stage(reconcilePipeline(e), "stg").WaitingSince).To(BeNil())

			dev.Status.HealthStatus = "Healthy"
			Expect(k8sClient.Status().Update(ctx, dev)).To(Succeed())
			at(e, start.Add(60*time.Hour))
			Expect(stage(reconcilePipeline(e), "stg").WaitingSince.Time).To(BeTemporally("==", start.Add(60*time.Hour)))
		})

		It("is skipped by a person, for that exact change only", func() {
			e := setup()
			healthyAll(e, "sha-1")
			pipeline(e, withWait)
			at(e, start)
			p := reconcilePipeline(e)
			proposal := stage(p, "stg").Proposal
			key := PromoteNowAnnotationPrefix + "stg"

			Expect(k8sClient.Get(ctx, e.pipe, p)).To(Succeed())
			p.Annotations = map[string]string{key: "000000000000"}
			Expect(k8sClient.Update(ctx, p)).To(Succeed())
			p = reconcilePipeline(e)
			Expect(e.git.pushes).To(BeEmpty())

			Expect(k8sClient.Get(ctx, e.pipe, p)).To(Succeed())
			p.Annotations[key] = proposal
			Expect(k8sClient.Update(ctx, p)).To(Succeed())
			p = reconcilePipeline(e)
			Expect(e.git.pushes).To(HaveLen(1))
			Expect(p.Annotations).NotTo(HaveKey(key), "skipping the wait is used once")
		})

		It("still asks for approval when the time has passed", func() {
			e := setup()
			healthyAll(e, "sha-1")
			pipeline(e, func(p *gitopsv1alpha1.Pipeline) {
				withWait(p)
				p.Spec.Stages[1].Approval = &gitopsv1alpha1.Approval{Required: true}
			})
			at(e, start)
			reconcilePipeline(e)
			at(e, start.Add(73*time.Hour))
			p := reconcilePipeline(e)
			Expect(e.git.pushes).To(BeEmpty())
			Expect(stage(p, "stg").Phase).To(Equal(PhaseWaitingApproval))
		})
	})

	It("promotes nothing while the pipeline is paused", func() {
		e := setup()
		healthyAll(e, "sha-1")
		pipeline(e, func(p *gitopsv1alpha1.Pipeline) { p.Spec.Paused = true })
		p := reconcilePipeline(e)
		Expect(e.git.pushes).To(BeEmpty())
		Expect(stage(p, "stg").Message).To(ContainSubstring("paused"))
	})

	It("holds a promotion until it is approved, and only that exact change", func() {
		e := setup()
		healthyAll(e, "sha-1")
		pipeline(e, func(p *gitopsv1alpha1.Pipeline) {
			p.Spec.Stages[1].Approval = &gitopsv1alpha1.Approval{Required: true, Groups: []string{"release"}}
		})

		p := reconcilePipeline(e)
		Expect(e.git.pushes).To(BeEmpty())
		stg := stage(p, "stg")
		Expect(stg.Phase).To(Equal(PhaseWaitingApproval))
		Expect(stg.Proposal).To(HaveLen(12))
		key := ApprovalAnnotationPrefix + "stg"
		Expect(stg.Message).To(ContainSubstring("proa pipeline approve " + e.pipe.Name + " stg (proposal " + stg.Proposal + ")"))

		By("approving some other change")
		Expect(k8sClient.Get(ctx, e.pipe, p)).To(Succeed())
		p.Annotations = map[string]string{key: "000000000000"}
		Expect(k8sClient.Update(ctx, p)).To(Succeed())
		p = reconcilePipeline(e)
		Expect(e.git.pushes).To(BeEmpty())
		Expect(stage(p, "stg").Phase).To(Equal(PhaseWaitingApproval))

		By("approving the proposal")
		Expect(k8sClient.Get(ctx, e.pipe, p)).To(Succeed())
		p.Annotations[key] = stg.Proposal
		p.Annotations[ApproverAnnotationPrefix+"stg"] = "rita@example.com"
		Expect(k8sClient.Update(ctx, p)).To(Succeed())
		p = reconcilePipeline(e)
		Expect(e.git.pushes).To(HaveLen(1))
		Expect(e.git.pushes[0].Message).To(ContainSubstring("Approved-by: rita@example.com"))
		Expect(p.Annotations).NotTo(HaveKey(ApproverAnnotationPrefix + "stg"))
		Expect(stage(p, "stg").Phase).To(Equal(PhasePromoting))
		Expect(p.Annotations).NotTo(HaveKey(key), "an approval is used once")
	})

	It("pushes a branch instead of committing when the strategy is PullRequest", func() {
		e := setup()
		healthyAll(e, "sha-1")
		pipeline(e, func(p *gitopsv1alpha1.Pipeline) { p.Spec.Strategy = "PullRequest" })

		p := reconcilePipeline(e)
		Expect(e.git.pushes).To(HaveLen(1))
		stg := stage(p, "stg")
		Expect(e.git.pushes[0].PushBranch).To(Equal("proacd/" + e.id + "/stg-" + stg.Proposal))
		Expect(e.git.pushes[0].BaseBranch).To(Equal("main"))
		Expect(stg.Branch).To(Equal(e.git.pushes[0].PushBranch))
		Expect(stg.Message).To(ContainSubstring("open a pull request into main"),
			"a host that cannot be told apart gets instructions, not an error")
		Expect(stg.Phase).To(Equal(PhasePromoting))
		Expect(stg.PullRequest).To(BeEmpty())

		By("reconciling again while the branch is still open")
		p = reconcilePipeline(e)
		Expect(e.git.pushes).To(HaveLen(1), "the branch must not be pushed twice")
		Expect(stage(p, "stg").Message).To(ContainSubstring("open a pull request"))
	})

	Context("with a Git host that can open pull requests", func() {
		prPipeline := func() (*env, *gitopsv1alpha1.Pipeline) {
			e := setup()
			e.forge = &fakeForge{}
			healthyAll(e, "sha-1")
			pipeline(e, func(p *gitopsv1alpha1.Pipeline) { p.Spec.Strategy = "PullRequest" })
			return e, reconcilePipeline(e)
		}

		It("opens a merge request for the pushed branch, once", func() {
			e, p := prPipeline()
			stg := stage(p, "stg")
			Expect(e.forge.created).To(HaveLen(1))
			Expect(stg.PullRequest).To(Equal("https://git.example/mr/1"))
			Expect(stg.Phase).To(Equal(PhasePromoting))
			Expect(stg.Message).To(ContainSubstring("https://git.example/mr/1 is waiting to be merged into main"))

			mr := e.forge.created[0]
			Expect(mr.Head).To(Equal(e.git.pushes[0].PushBranch))
			Expect(mr.Base).To(Equal("main"))
			Expect(mr.Title).To(Equal("Promote " + e.id + " from dev to stg"))
			Expect(mr.Description).To(ContainSubstring(stg.Proposal))
			Expect(mr.Description).To(ContainSubstring("image.yaml"))

			By("reconciling again: the same merge request is followed, not duplicated")
			p = reconcilePipeline(e)
			Expect(e.forge.created).To(HaveLen(1))
			Expect(e.git.pushes).To(HaveLen(1))
			Expect(stage(p, "stg").PullRequest).To(Equal("https://git.example/mr/1"))
		})

		It("passes the repository settings and the token to the host client", func() {
			e, _ := prPipeline()
			Expect(e.forge.options.RepoURL).To(Equal("https://example.com/r.git"))
			Expect(e.forge.options.Token).To(BeEmpty(), "this repository has no credentials")
		})

		Context("with a token of the pipeline", func() {
			withToken := func(secret *corev1.Secret) (*env, *gitopsv1alpha1.Pipeline) {
				e := setup()
				e.forge = &fakeForge{}
				healthyAll(e, "sha-1")
				if secret != nil {
					secret.Namespace = ProjectNamespace(e.id)
					Expect(k8sClient.Create(ctx, secret)).To(Succeed())
					DeferCleanup(func() { _ = k8sClient.Delete(ctx, secret) })
				}
				pipeline(e, func(p *gitopsv1alpha1.Pipeline) {
					p.Spec.Strategy = "PullRequest"
					p.Spec.PullRequest = &gitopsv1alpha1.PullRequestSettings{SecretRef: &gitopsv1alpha1.SecretReference{Name: "forge-token"}}
				})
				return e, reconcilePipeline(e)
			}

			It("opens the request with it, instead of the credentials of the repository", func() {
				e, p := withToken(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "forge-token"}, Data: map[string][]byte{"token": []byte(" glpat-pipeline\n")}})
				Expect(e.forge.options.Token).To(Equal("glpat-pipeline"))
				Expect(stage(p, "stg").PullRequest).To(Equal("https://git.example/mr/1"))
			})

			It("says when the Secret does not exist", func() {
				_, p := withToken(nil)
				ready := meta.FindStatusCondition(p.Status.Conditions, ConditionReady)
				Expect(ready.Status).To(Equal(metav1.ConditionFalse))
				Expect(ready.Reason).To(Equal("PullRequestTokenNotFound"))
			})

			It("says when the Secret has no token", func() {
				_, p := withToken(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "forge-token"}, Data: map[string][]byte{"other": []byte("x")}})
				Expect(meta.FindStatusCondition(p.Status.Conditions, ConditionReady).Reason).To(Equal("PullRequestTokenEmpty"))
			})
		})

		It("reports a merge request closed without merging", func() {
			e, _ := prPipeline()
			e.forge.state = forge.StateClosed
			p := reconcilePipeline(e)
			stg := stage(p, "stg")
			Expect(stg.Phase).To(Equal(PhaseFailed))
			Expect(stg.Message).To(ContainSubstring("closed without merging"))
			Expect(e.forge.created).To(HaveLen(1), "a closed merge request is not reopened behind the user's back")
		})

		It("keeps the branch and reports when the host refuses", func() {
			e := setup()
			e.forge = &fakeForge{err: errors.New("HTTP 401: unauthorized")}
			healthyAll(e, "sha-1")
			pipeline(e, func(p *gitopsv1alpha1.Pipeline) { p.Spec.Strategy = "PullRequest" })
			p := reconcilePipeline(e)
			stg := stage(p, "stg")
			Expect(e.git.pushes).To(HaveLen(1))
			Expect(stg.Phase).To(Equal(PhaseFailed))
			Expect(stg.Message).To(ContainSubstring("401"))
			Expect(stg.Branch).NotTo(BeEmpty())

			By("opening it on a later reconcile, once the host works")
			e.forge.err = nil
			p = reconcilePipeline(e)
			Expect(e.git.pushes).To(HaveLen(1))
			Expect(stage(p, "stg").PullRequest).To(Equal("https://git.example/mr/1"))
		})

		It("says who approved in the merge request", func() {
			e := setup()
			e.forge = &fakeForge{}
			healthyAll(e, "sha-1")
			pipeline(e, func(p *gitopsv1alpha1.Pipeline) {
				p.Spec.Strategy = "PullRequest"
				p.Spec.Stages[1].Approval = &gitopsv1alpha1.Approval{Required: true}
			})
			p := reconcilePipeline(e)
			stg := stage(p, "stg")
			Expect(k8sClient.Get(ctx, e.pipe, p)).To(Succeed())
			p.Annotations = map[string]string{
				ApprovalAnnotationPrefix + "stg": stg.Proposal, ApproverAnnotationPrefix + "stg": "rita@example.com",
			}
			Expect(k8sClient.Update(ctx, p)).To(Succeed())
			reconcilePipeline(e)
			Expect(e.forge.created).To(HaveLen(1))
			Expect(e.forge.created[0].Description).To(ContainSubstring("Approved by: rita@example.com"))

			By("reconciling after the approval was consumed: the merge request is followed, not asked about again")
			p = reconcilePipeline(e)
			stg = stage(p, "stg")
			Expect(stg.Phase).To(Equal(PhasePromoting))
			Expect(stg.PullRequest).To(Equal("https://git.example/mr/1"))
			Expect(e.forge.created).To(HaveLen(1))
			Expect(e.git.pushes).To(HaveLen(1))
		})
	})

	It("reports missing environments and repositories", func() {
		e := setup()
		healthyAll(e, "sha-1")
		pipeline(e, func(p *gitopsv1alpha1.Pipeline) {
			p.Spec.Stages[2].Environment = "does-not-exist"
		})
		p := reconcilePipeline(e)
		cond := meta.FindStatusCondition(p.Status.Conditions, ConditionReady)
		Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		Expect(cond.Reason).To(Equal("EnvironmentNotFound"))

		Expect(k8sClient.Get(ctx, e.pipe, p)).To(Succeed())
		p.Spec.Stages[2].Environment = e.id + "-prod"
		p.Spec.Repository = "does-not-exist"
		Expect(k8sClient.Update(ctx, p)).To(Succeed())
		p = reconcilePipeline(e)
		Expect(meta.FindStatusCondition(p.Status.Conditions, ConditionReady).Reason).To(Equal("RepositoryNotFound"))
	})

	It("rejects file patterns that could leave the environment", func() {
		e := setup()
		healthyAll(e, "sha-1")
		pipeline(e, func(p *gitopsv1alpha1.Pipeline) { p.Spec.Files = []string{"../secrets.yaml"} })
		p := reconcilePipeline(e)
		Expect(meta.FindStatusCondition(p.Status.Conditions, ConditionReady).Reason).To(Equal("InvalidSpec"))
		Expect(e.git.pushes).To(BeEmpty())
	})
})
