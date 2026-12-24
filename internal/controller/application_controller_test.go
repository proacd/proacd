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
	"fmt"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/git"
)

// fakeFetcher writes files instead of cloning a repository.
type fakeFetcher struct {
	files map[string]string
	sha   string
	// commits, when it has the revision asked for, serves those files and answers with that revision: an old commit.
	commits map[string]map[string]string
}

func (f *fakeFetcher) Fetch(_ context.Context, _ git.Options, revision string, dest string) (string, error) {
	files, sha := f.files, f.sha
	if old, ok := f.commits[revision]; ok {
		files, sha = old, revision
	}
	for name, content := range files {
		p := filepath.Join(dest, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return "", err
		}
	}
	return sha, nil
}

func configMap(name, value string) string {
	return fmt.Sprintf("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: %s\ndata:\n  key: %s\n", name, value)
}

var _ = Describe("Application Controller", func() {
	ctx := context.Background()
	counter := 0

	type env struct {
		id      string
		fetcher *fakeFetcher
		app     types.NamespacedName
	}

	// setup creates a Project, a Repository and the fetcher for one test.
	setup := func(project gitopsv1alpha1.ProjectSpec) *env {
		counter++
		e := &env{id: fmt.Sprintf("app%d", counter), fetcher: &fakeFetcher{sha: "sha-1"}}

		create := func(obj client.Object) {
			Expect(k8sClient.Create(ctx, obj)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, obj) })
		}
		create(&gitopsv1alpha1.Project{
			ObjectMeta: metav1.ObjectMeta{Name: e.id, Namespace: "default"},
			Spec:       project,
		})
		Expect(EnsureProjectNamespace(ctx, k8sClient, e.id)).To(Succeed())
		create(&gitopsv1alpha1.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: e.id, Namespace: "default"},
			Spec:       gitopsv1alpha1.RepositorySpec{URL: "https://example.com/r.git"},
		})
		return e
	}

	openProject := func(_ string) gitopsv1alpha1.ProjectSpec {
		return gitopsv1alpha1.ProjectSpec{
			SourceRepositories: []string{"*"},
			Destinations:       []gitopsv1alpha1.ProjectDestination{{Cluster: InClusterName, Namespace: "default"}},
		}
	}

	createApp := func(e *env, policy *gitopsv1alpha1.SyncPolicy) {
		app := &gitopsv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: e.id, Namespace: ProjectNamespace(e.id)},
			Spec: gitopsv1alpha1.ApplicationSpec{
				Project:     e.id,
				Source:      gitopsv1alpha1.ApplicationSource{Repository: e.id},
				Destination: gitopsv1alpha1.ApplicationDestination{Cluster: InClusterName, Namespace: "default"},
				SyncPolicy:  policy,
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
		e.app = types.NamespacedName{Name: e.id, Namespace: ProjectNamespace(e.id)}
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, app) })
	}

	reconcileApp := func(e *env) *gitopsv1alpha1.Application {
		resolver, err := NewInClusterResolver(cfg, k8sClient.RESTMapper())
		Expect(err).NotTo(HaveOccurred())
		r := &ApplicationReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Fetcher: e.fetcher, Clusters: resolver}
		_, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: e.app})
		Expect(err).NotTo(HaveOccurred())
		got := &gitopsv1alpha1.Application{}
		Expect(k8sClient.Get(ctx, e.app, got)).To(Succeed())
		return got
	}

	getCM := func(name string) (*corev1.ConfigMap, error) {
		cm := &corev1.ConfigMap{}
		err := k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: "default"}, cm)
		return cm, err
	}

	cleanCM := func(names ...string) {
		DeferCleanup(func() {
			for _, n := range names {
				_ = k8sClient.Delete(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: n, Namespace: "default"}})
			}
		})
	}

	// ask has the controller see a request for a sync (or a rollback to a revision) from a person.
	ask := func(e *env, annotation, value string) *gitopsv1alpha1.Application {
		app := &gitopsv1alpha1.Application{}
		Expect(k8sClient.Get(ctx, e.app, app)).To(Succeed())
		app.Annotations = map[string]string{AnnotationSync: "rita"}
		if annotation == AnnotationRollback {
			app.Annotations[AnnotationRollback] = value
		}
		Expect(k8sClient.Update(ctx, app)).To(Succeed())
		return reconcileApp(e)
	}

	automated := func(prune, selfHeal bool) *gitopsv1alpha1.SyncPolicy {
		return &gitopsv1alpha1.SyncPolicy{Automated: &gitopsv1alpha1.AutomatedSync{Prune: prune, SelfHeal: selfHeal}}
	}

	readyCondition := func(app *gitopsv1alpha1.Application) *metav1.Condition {
		return meta.FindStatusCondition(app.Status.Conditions, ConditionReady)
	}

	It("reports OutOfSync without syncing when the policy is manual, then syncs on request", func() {
		e := setup(openProject(""))
		cm := e.id + "-cm"
		cleanCM(cm)
		e.fetcher.files = map[string]string{"cm.yaml": configMap(cm, "one")}
		createApp(e, nil)

		app := reconcileApp(e)
		Expect(app.Status.SyncStatus).To(Equal("OutOfSync"))
		Expect(app.Status.OutOfSyncReason).To(ContainSubstring("ConfigMap/default/" + cm + ": does not exist in the cluster"))
		Expect(app.Status.HealthStatus).To(Equal("Missing"))
		_, err := getCM(cm)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())

		// Ask for a sync.
		Expect(k8sClient.Get(ctx, e.app, app)).To(Succeed())
		app.Annotations = map[string]string{AnnotationSync: "now"}
		Expect(k8sClient.Update(ctx, app)).To(Succeed())

		app = reconcileApp(e)
		Expect(app.Status.SyncStatus).To(Equal("Synced"))
		Expect(app.Status.HealthStatus).To(Equal("Healthy"))
		Expect(app.Annotations).NotTo(HaveKey(AnnotationSync))
		Expect(app.Status.Revision).To(Equal("sha-1"))
		got, err := getCM(cm)
		Expect(err).NotTo(HaveOccurred())
		Expect(got.Data["key"]).To(Equal("one"))
		Expect(got.Labels).To(HaveKeyWithValue(LabelApplication, e.id))
	})

	It("syncs automatically and records the inventory", func() {
		e := setup(openProject(""))
		cm := e.id + "-cm"
		cleanCM(cm)
		e.fetcher.files = map[string]string{"cm.yaml": configMap(cm, "one")}
		createApp(e, automated(false, false))

		app := reconcileApp(e)
		Expect(app.Status.SyncStatus).To(Equal("Synced"))
		Expect(app.Status.SourceRevision).To(Equal("sha-1"))
		Expect(app.Status.LastSyncedAt).NotTo(BeNil())
		Expect(app.Status.Resources).To(HaveLen(1))
		Expect(readyCondition(app).Status).To(Equal(metav1.ConditionTrue))
	})

	It("creates the destination namespace only when asked to", func() {
		anyNamespace := openProject("")
		anyNamespace.Destinations = []gitopsv1alpha1.ProjectDestination{{Cluster: InClusterName, Namespace: "*"}}
		e := setup(anyNamespace)
		ns := e.id + "-ns"
		e.fetcher.files = map[string]string{"cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\n  namespace: " + ns + "\ndata: {a: b}\n"}
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}) })
		createApp(e, nil)
		var app gitopsv1alpha1.Application
		Expect(k8sClient.Get(ctx, e.app, &app)).To(Succeed())
		app.Spec.Destination.Namespace = ns
		app.Spec.SyncPolicy = &gitopsv1alpha1.SyncPolicy{Automated: &gitopsv1alpha1.AutomatedSync{}}
		Expect(k8sClient.Update(ctx, &app)).To(Succeed())

		By("failing to sync while the namespace is missing")
		got := reconcileApp(e)
		Expect(readyCondition(got).Status).To(Equal(metav1.ConditionFalse))
		Expect(readyCondition(got).Reason).To(Equal("SyncFailed"))

		By("creating it once createNamespace is on")
		Expect(k8sClient.Get(ctx, e.app, &app)).To(Succeed())
		app.Spec.SyncPolicy.CreateNamespace = true
		Expect(k8sClient.Update(ctx, &app)).To(Succeed())
		got = reconcileApp(e)
		Expect(got.Status.SyncStatus).To(Equal("Synced"))
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: ns}, &corev1.Namespace{})).To(Succeed())
		Expect(got.Status.Resources).To(HaveLen(1), "the namespace is not part of the application")
	})

	It("deletes what the application deployed only when its deletionPolicy is Delete", func() {
		for _, policy := range []string{"Orphan", "Delete"} {
			e := setup(openProject(""))
			cm := e.id + "-cm"
			cleanCM(cm)
			e.fetcher.files = map[string]string{"cm.yaml": configMap(cm, "one")}
			createApp(e, automated(true, false))
			var app gitopsv1alpha1.Application
			Expect(k8sClient.Get(ctx, e.app, &app)).To(Succeed())
			app.Spec.DeletionPolicy = policy
			Expect(k8sClient.Update(ctx, &app)).To(Succeed())

			got := reconcileApp(e)
			Expect(got.Status.SyncStatus).To(Equal("Synced"))
			Expect(controllerutil.ContainsFinalizer(got, finalizerResources)).To(Equal(policy == "Delete"),
				"only an application that deletes its resources is held back")

			Expect(k8sClient.Delete(ctx, got)).To(Succeed())
			resolver, err := NewInClusterResolver(cfg, k8sClient.RESTMapper())
			Expect(err).NotTo(HaveOccurred())
			r := &ApplicationReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Fetcher: e.fetcher, Clusters: resolver}
			_, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: e.app})
			Expect(err).NotTo(HaveOccurred())

			Expect(apierrors.IsNotFound(k8sClient.Get(ctx, e.app, &gitopsv1alpha1.Application{}))).To(BeTrue(), "%s: the application is gone", policy)
			_, err = getCM(cm)
			if policy == "Delete" {
				Expect(apierrors.IsNotFound(err)).To(BeTrue(), "Delete removes the ConfigMap")
			} else {
				Expect(err).NotTo(HaveOccurred(), "Orphan keeps the ConfigMap")
			}
		}
	})

	It("reverts drift only when selfHeal is on", func() {
		drift := func(cm string) {
			got, err := getCM(cm)
			Expect(err).NotTo(HaveOccurred())
			got.Data["key"] = "changed"
			Expect(k8sClient.Update(ctx, got)).To(Succeed())
		}

		healing := setup(openProject(""))
		cmA := healing.id + "-cm"
		cleanCM(cmA)
		healing.fetcher.files = map[string]string{"cm.yaml": configMap(cmA, "one")}
		createApp(healing, automated(false, true))
		reconcileApp(healing)
		drift(cmA)
		app := reconcileApp(healing)
		Expect(app.Status.SyncStatus).To(Equal("Synced"))
		got, _ := getCM(cmA)
		Expect(got.Data["key"]).To(Equal("one"))

		passive := setup(openProject(""))
		cmB := passive.id + "-cm"
		cleanCM(cmB)
		passive.fetcher.files = map[string]string{"cm.yaml": configMap(cmB, "one")}
		createApp(passive, automated(false, false))
		reconcileApp(passive)
		drift(cmB)
		app = reconcileApp(passive)
		Expect(app.Status.SyncStatus).To(Equal("OutOfSync"))
		Expect(app.Status.OutOfSyncReason).To(ContainSubstring("data.key: want one, cluster has changed"))
		got, _ = getCM(cmB)
		Expect(got.Data["key"]).To(Equal("changed"))
	})

	It("applies nothing by itself while paused, but syncs when asked", func() {
		e := setup(openProject(""))
		cm := e.id + "-cm"
		cleanCM(cm)
		e.fetcher.files = map[string]string{"cm.yaml": configMap(cm, "one")}
		createApp(e, automated(false, true))
		setPaused := func(paused bool) {
			var app gitopsv1alpha1.Application
			Expect(k8sClient.Get(ctx, e.app, &app)).To(Succeed())
			app.Spec.Paused = paused
			Expect(k8sClient.Update(ctx, &app)).To(Succeed())
		}
		setPaused(true)

		Expect(reconcileApp(e).Status.SyncStatus).To(Equal("OutOfSync"))
		_, err := getCM(cm)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())

		setPaused(false)
		Expect(reconcileApp(e).Status.SyncStatus).To(Equal("Synced"))
	})

	It("syncs a new revision even without selfHeal", func() {
		e := setup(openProject(""))
		cm := e.id + "-cm"
		cleanCM(cm)
		e.fetcher.files = map[string]string{"cm.yaml": configMap(cm, "one")}
		createApp(e, automated(false, false))
		reconcileApp(e)

		e.fetcher.files = map[string]string{"cm.yaml": configMap(cm, "two")}
		e.fetcher.sha = "sha-2"
		app := reconcileApp(e)
		Expect(app.Status.SyncStatus).To(Equal("Synced"))
		Expect(app.Status.Revision).To(Equal("sha-2"))
		got, _ := getCM(cm)
		Expect(got.Data["key"]).To(Equal("two"))
	})

	Context("history and rollback", func() {
		// synced makes an application that has synced three revisions of one ConfigMap, with automatic sync off.
		synced := func() (*env, string, *gitopsv1alpha1.Application) {
			e := setup(openProject(""))
			cm := e.id + "-cm"
			cleanCM(cm)
			createApp(e, nil)
			var app *gitopsv1alpha1.Application
			for i, v := range []string{"one", "two", "three"} {
				e.fetcher.files = map[string]string{"cm.yaml": configMap(cm, v)}
				e.fetcher.sha = fmt.Sprintf("sha-%d", i+1)
				e.fetcher.commits = map[string]map[string]string{}
				app = ask(e, AnnotationSync, "rita")
			}
			e.fetcher.commits = map[string]map[string]string{"sha-1": {"cm.yaml": configMap(cm, "one")}}
			return e, cm, app
		}

		It("records each sync with who asked and how", func() {
			_, _, app := synced()
			h := app.Status.History
			Expect(h).To(HaveLen(3))
			Expect([]string{h[0].Revision, h[1].Revision, h[2].Revision}).To(Equal([]string{"sha-1", "sha-2", "sha-3"}))
			Expect([]int64{h[0].ID, h[1].ID, h[2].ID}).To(Equal([]int64{1, 2, 3}))
			Expect(h[2].Trigger).To(Equal("Manual"))
			Expect(h[2].By).To(Equal("rita"))
			Expect(h[2].SyncedAt.IsZero()).To(BeFalse())
		})

		It("keeps only the last ten", func() {
			e := setup(openProject(""))
			cm := e.id + "-cm"
			cleanCM(cm)
			createApp(e, nil)
			var app *gitopsv1alpha1.Application
			for i := 1; i <= 12; i++ {
				e.fetcher.files = map[string]string{"cm.yaml": configMap(cm, fmt.Sprintf("v%d", i))}
				e.fetcher.sha = fmt.Sprintf("sha-%d", i)
				app = ask(e, AnnotationSync, "rita")
			}
			Expect(app.Status.History).To(HaveLen(10))
			Expect(app.Status.History[0].ID).To(Equal(int64(3)))
			Expect(app.Status.History[9].ID).To(Equal(int64(12)))
		})

		It("does not record the syncs of self-heal for the same revision", func() {
			e := setup(openProject(""))
			cm := e.id + "-cm"
			cleanCM(cm)
			e.fetcher.files = map[string]string{"cm.yaml": configMap(cm, "one")}
			createApp(e, automated(false, true))
			reconcileApp(e)
			for range 3 {
				got, err := getCM(cm)
				Expect(err).NotTo(HaveOccurred())
				got.Data["key"] = "changed"
				Expect(k8sClient.Update(ctx, got)).To(Succeed())
				reconcileApp(e)
			}
			app := reconcileApp(e)
			Expect(app.Status.History).To(HaveLen(1))
			Expect(app.Status.History[0].Trigger).To(Equal("Automated"))
		})

		It("syncs an earlier revision on request, and says the source is somewhere newer", func() {
			e, cm, app := synced()
			Expect(app.Status.SourceRevision).To(Equal("sha-3"))
			app = ask(e, AnnotationRollback, "sha-1")

			got, err := getCM(cm)
			Expect(err).NotTo(HaveOccurred())
			Expect(got.Data["key"]).To(Equal("one"))
			Expect(app.Annotations).NotTo(HaveKey(AnnotationRollback))
			Expect(app.Status.Revision).To(Equal("sha-1"))
			Expect(app.Status.SourceRevision).To(Equal("sha-3"), "the tip of the source is not the commit that was fetched")
			Expect(app.Status.SyncStatus).To(Equal("OutOfSync"))
			Expect(app.Status.OutOfSyncReason).To(ContainSubstring("Rolled back to sha-1"))
			last := app.Status.History[len(app.Status.History)-1]
			Expect([]string{last.Trigger, last.Revision, last.By}).To(Equal([]string{"Rollback", "sha-1", "rita"}))
			Expect(last.ID).To(Equal(int64(4)))
		})

		It("refuses to roll back while automatic sync is on", func() {
			e, cm, _ := synced()
			app := &gitopsv1alpha1.Application{}
			Expect(k8sClient.Get(ctx, e.app, app)).To(Succeed())
			app.Spec.SyncPolicy = automated(false, false)
			Expect(k8sClient.Update(ctx, app)).To(Succeed())

			app = ask(e, AnnotationRollback, "sha-1")
			Expect(readyCondition(app).Status).To(Equal(metav1.ConditionFalse))
			Expect(readyCondition(app).Reason).To(Equal("RollbackDenied"))
			Expect(readyCondition(app).Message).To(ContainSubstring("pause the application"))
			got, _ := getCM(cm)
			Expect(got.Data["key"]).NotTo(Equal("one"))
		})
	})

	It("prunes objects that left Git only when prune is on", func() {
		for _, prune := range []bool{true, false} {
			e := setup(openProject(""))
			keep, drop := e.id+"-keep", e.id+"-drop"
			cleanCM(keep, drop)
			e.fetcher.files = map[string]string{"a.yaml": configMap(keep, "x"), "b.yaml": configMap(drop, "x")}
			createApp(e, automated(prune, false))
			app := reconcileApp(e)
			Expect(app.Status.Resources).To(HaveLen(2))

			e.fetcher.files = map[string]string{"a.yaml": configMap(keep, "x")}
			e.fetcher.sha = "sha-2"
			// The fake writes files into a fresh directory every time, so b.yaml is gone.
			app = reconcileApp(e)

			_, err := getCM(drop)
			if prune {
				Expect(apierrors.IsNotFound(err)).To(BeTrue())
				Expect(app.Status.SyncStatus).To(Equal("Synced"))
				Expect(app.Status.Resources).To(HaveLen(1))
			} else {
				Expect(err).NotTo(HaveOccurred())
				Expect(app.Status.SyncStatus).To(Equal("OutOfSync"))
				Expect(app.Status.OutOfSyncReason).To(ContainSubstring("no longer in Git"))
			}
		}
	})

	It("keeps a project inside its folder of the configuration repository", func() {
		e := setup(openProject(""))
		var repo gitopsv1alpha1.Repository
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: HubNamespace, Name: e.id}, &repo)).To(Succeed())
		repo.Annotations = map[string]string{configrepo.Annotation: "true"}
		Expect(k8sClient.Update(ctx, &repo)).To(Succeed())
		e.fetcher.files = map[string]string{"cm.yaml": configMap(e.id, "x")}
		createApp(e, automated(false, false))
		app := reconcileApp(e)
		Expect(readyCondition(app).Reason).To(Equal("ProjectDenied"))
		Expect(readyCondition(app).Message).To(ContainSubstring("may only use paths inside projects/"))
	})

	It("denies repositories and namespaces the project does not allow", func() {
		noRepo := setup(gitopsv1alpha1.ProjectSpec{
			Destinations: []gitopsv1alpha1.ProjectDestination{{Cluster: InClusterName, Namespace: "*"}},
		})
		noRepo.fetcher.files = map[string]string{"cm.yaml": configMap(noRepo.id, "x")}
		createApp(noRepo, automated(false, false))
		app := reconcileApp(noRepo)
		Expect(readyCondition(app).Status).To(Equal(metav1.ConditionFalse))
		Expect(readyCondition(app).Reason).To(Equal("ProjectDenied"))

		otherNS := setup(openProject(""))
		otherNS.fetcher.files = map[string]string{"cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n  namespace: kube-system\n"}
		createApp(otherNS, automated(false, false))
		app = reconcileApp(otherNS)
		Expect(readyCondition(app).Reason).To(Equal("ProjectDenied"))
		Expect(readyCondition(app).Message).To(ContainSubstring("kube-system"))
	})

	It("refuses an application that is not in the namespace of its project", func() {
		e := setup(openProject(""))
		e.fetcher.files = map[string]string{"cm.yaml": configMap(e.id, "x")}
		app := &gitopsv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: e.id, Namespace: "default"},
			Spec: gitopsv1alpha1.ApplicationSpec{
				Project: e.id, Source: gitopsv1alpha1.ApplicationSource{Repository: e.id},
				Destination: gitopsv1alpha1.ApplicationDestination{Cluster: InClusterName, Namespace: "default"},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, app) })
		e.app = types.NamespacedName{Name: e.id, Namespace: "default"}
		got := reconcileApp(e)
		Expect(readyCondition(got).Reason).To(Equal("WrongNamespace"))
		Expect(readyCondition(got).Message).To(ContainSubstring(ProjectNamespace(e.id)))
	})

	It("deploys to the cluster and namespace of its environment, and follows it", func() {
		e := setup(openProject(""))
		e.fetcher.files = map[string]string{"cm.yaml": configMap(e.id, "x")}
		cleanCM(e.id)
		environment := &gitopsv1alpha1.Environment{
			ObjectMeta: metav1.ObjectMeta{Name: e.id, Namespace: ProjectNamespace(e.id)},
			Spec:       gitopsv1alpha1.EnvironmentSpec{Project: e.id, Cluster: InClusterName, Namespace: "default"},
		}
		Expect(k8sClient.Create(ctx, environment)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, environment) })
		app := &gitopsv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: e.id, Namespace: ProjectNamespace(e.id)},
			Spec: gitopsv1alpha1.ApplicationSpec{
				Project: e.id, Environment: e.id, Source: gitopsv1alpha1.ApplicationSource{Repository: e.id},
				SyncPolicy: automated(false, false),
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed(), "no destination is needed with an environment")
		e.app = types.NamespacedName{Name: e.id, Namespace: ProjectNamespace(e.id)}
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, app) })

		got := reconcileApp(e)
		Expect(got.Spec.Destination).To(Equal(gitopsv1alpha1.ApplicationDestination{Cluster: InClusterName, Namespace: "default"}))
		Expect(readyCondition(got).Status).To(Equal(metav1.ConditionTrue))

		// The environment of another project is refused, and so is one that is gone.
		environment.Spec.Project = "someone-else"
		Expect(k8sClient.Update(ctx, environment)).To(Succeed())
		Expect(readyCondition(reconcileApp(e)).Reason).To(Equal("EnvironmentDenied"))
		Expect(k8sClient.Delete(ctx, environment)).To(Succeed())
		Expect(readyCondition(reconcileApp(e)).Reason).To(Equal("EnvironmentNotFound"))
	})

	It("denies cluster scoped kinds unless the project lists them", func() {
		manifest := "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata:\n  name: %s\nrules: []\n"

		denied := setup(openProject(""))
		denied.fetcher.files = map[string]string{"cr.yaml": fmt.Sprintf(manifest, denied.id)}
		createApp(denied, automated(false, false))
		app := reconcileApp(denied)
		Expect(readyCondition(app).Reason).To(Equal("ProjectDenied"))
		Expect(readyCondition(app).Message).To(ContainSubstring("ClusterRole"))

		spec := openProject("")
		spec.ClusterResources = []string{"ClusterRole"}
		allowed := setup(spec)
		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: allowed.id}})
		})
		allowed.fetcher.files = map[string]string{"cr.yaml": fmt.Sprintf(manifest, allowed.id)}
		createApp(allowed, automated(false, false))
		app = reconcileApp(allowed)
		Expect(readyCondition(app).Status).To(Equal(metav1.ConditionTrue))
		Expect(app.Status.SyncStatus).To(Equal("Synced"))
	})

	It("installs software the hub carries, with no repository", func() {
		spec := openProject("")
		spec.SourceRepositories = nil
		spec.Destinations = []gitopsv1alpha1.ProjectDestination{{Cluster: InClusterName, Namespace: "*"}}
		spec.ClusterResources = []string{"*"}
		e := setup(spec)
		DeferCleanup(func() {
			// The operator is not meant to stay in the cluster the other tests share.
			crds := &unstructured.UnstructuredList{}
			crds.SetGroupVersionKind(schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinitionList"})
			if err := k8sClient.List(ctx, crds); err == nil {
				for i := range crds.Items {
					if crds.Items[i].GetLabels()[LabelApplication] == e.id {
						_ = k8sClient.Delete(ctx, &crds.Items[i])
					}
				}
			}
		})
		app := &gitopsv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: e.id, Namespace: ProjectNamespace(e.id)},
			Spec: gitopsv1alpha1.ApplicationSpec{
				Project:     e.id,
				Source:      gitopsv1alpha1.ApplicationSource{Builtin: "external-secrets"},
				Destination: gitopsv1alpha1.ApplicationDestination{Cluster: InClusterName, Namespace: "external-secrets"},
				SyncPolicy:  &gitopsv1alpha1.SyncPolicy{Automated: &gitopsv1alpha1.AutomatedSync{}, CreateNamespace: true},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
		e.app = types.NamespacedName{Name: e.id, Namespace: ProjectNamespace(e.id)}
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, app) })

		got := reconcileApp(e)
		Expect(readyCondition(got).Status).To(Equal(metav1.ConditionTrue), readyCondition(got).Message)
		Expect(got.Status.SyncStatus).To(Equal("Synced"), got.Status.OutOfSyncReason)
		Expect(got.Status.SourceRevision).To(Equal("v2.15.0"))

		crd := &unstructured.Unstructured{}
		crd.SetGroupVersionKind(schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"})
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "externalsecrets.external-secrets.io"}, crd)).To(Succeed())
		Expect(crd.GetLabels()).To(HaveKeyWithValue(LabelApplication, e.id))
	})

	It("fails clearly for unknown clusters and missing repositories", func() {
		e := setup(gitopsv1alpha1.ProjectSpec{
			SourceRepositories: []string{"*"},
			Destinations:       []gitopsv1alpha1.ProjectDestination{{Cluster: "*", Namespace: "*"}},
		})
		app := &gitopsv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: e.id, Namespace: ProjectNamespace(e.id)},
			Spec: gitopsv1alpha1.ApplicationSpec{
				Project:     e.id,
				Source:      gitopsv1alpha1.ApplicationSource{Repository: e.id},
				Destination: gitopsv1alpha1.ApplicationDestination{Cluster: "far-away", Namespace: "default"},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, app) })
		e.app = types.NamespacedName{Name: e.id, Namespace: ProjectNamespace(e.id)}

		got := reconcileApp(e)
		Expect(readyCondition(got).Reason).To(Equal("ClusterUnavailable"))
		Expect(got.Status.SyncStatus).To(Equal("Unknown"))

		Expect(k8sClient.Get(ctx, e.app, got)).To(Succeed())
		got.Spec.Source.Repository = "does-not-exist"
		Expect(k8sClient.Update(ctx, got)).To(Succeed())
		got = reconcileApp(e)
		Expect(readyCondition(got).Reason).To(Equal("RepositoryNotFound"))
	})
})
