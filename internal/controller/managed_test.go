package controller

import (
	"context"
	"strings"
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
)

var _ = Describe("Application managed by ProaCD", func() {
	ctx := context.Background()

	It("renders the templates of the commit the configuration names, with its values", func() {
		id, commit := "managed", strings.Repeat("a", 40)
		template := func(extra string) map[string]string {
			return map[string]string{"proacd/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: managed-cm\ndata:\n  tag: {{ .Values.image.tag | quote }}\n  made: " + extra + "\n"}
		}
		// The checkout of the configuration repository, and the one of the application at the commit it names.
		fetcher := &fakeFetcher{sha: "config-1", commits: map[string]map[string]string{commit: template("tested")}}
		fetcher.files = template("tip")
		fetcher.files["projects/"+id+"/apps/api/values.yaml"] = "image:\n  repository: nginx\n"
		fetcher.files["projects/"+id+"/apps/api/dev/release.yaml"] = "image:\n  tag: \"1.2.0\"\ntemplates:\n  revision: " + commit + "\n"

		Expect(EnsureProjectNamespace(ctx, k8sClient, id)).To(Succeed())
		project := &gitopsv1alpha1.Project{
			ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: "default"},
			// The project lists only the repository of its application: the configuration one is open to all.
			Spec: gitopsv1alpha1.ProjectSpec{SourceRepositories: []string{"code"}, Destinations: []gitopsv1alpha1.ProjectDestination{{Cluster: InClusterName, Namespace: "default"}}},
		}
		Expect(k8sClient.Create(ctx, project)).To(Succeed())
		code := &gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Name: "code", Namespace: "default"}, Spec: gitopsv1alpha1.RepositorySpec{URL: "https://example.com/code.git"}}
		config := &gitopsv1alpha1.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "managed-config", Namespace: "default", Annotations: map[string]string{configrepo.Annotation: "true"}},
			Spec:       gitopsv1alpha1.RepositorySpec{URL: "https://example.com/config.git"},
		}
		Expect(k8sClient.Create(ctx, code)).To(Succeed())
		Expect(k8sClient.Create(ctx, config)).To(Succeed())
		app := &gitopsv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: "api-dev", Namespace: ProjectNamespace(id)},
			Spec: gitopsv1alpha1.ApplicationSpec{
				Project: id,
				Source: gitopsv1alpha1.ApplicationSource{Repository: "code", Path: "proacd", Values: &gitopsv1alpha1.ValuesSource{
					Repository: config.Name, Path: "projects/" + id + "/apps/api", Files: []string{"values.yaml", "dev/release.yaml"},
				}},
				Destination: gitopsv1alpha1.ApplicationDestination{Cluster: InClusterName, Namespace: "default"},
				SyncPolicy:  &gitopsv1alpha1.SyncPolicy{Automated: &gitopsv1alpha1.AutomatedSync{}},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "managed-cm", Namespace: "default"}})
			_ = k8sClient.Delete(ctx, app)
			_ = k8sClient.Delete(ctx, config)
			_ = k8sClient.Delete(ctx, code)
			_ = k8sClient.Delete(ctx, project)
		})

		resolver, err := NewInClusterResolver(cfg, k8sClient.RESTMapper())
		Expect(err).NotTo(HaveOccurred())
		r := &ApplicationReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Fetcher: fetcher, Clusters: resolver}
		key := types.NamespacedName{Name: app.Name, Namespace: app.Namespace}
		reconcile := func() *gitopsv1alpha1.Application {
			_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
			got := &gitopsv1alpha1.Application{}
			Expect(k8sClient.Get(ctx, key, got)).To(Succeed())
			return got
		}

		got := reconcile()
		Expect(got.Status.SyncStatus).To(Equal("Synced"), meta.FindStatusCondition(got.Status.Conditions, ConditionReady).Message)
		Expect(got.Status.Revision).To(Equal("config-1"))
		Expect(got.Status.TemplatesRevision).To(Equal(commit))
		cm := &corev1.ConfigMap{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "managed-cm", Namespace: "default"}, cm)).To(Succeed())
		Expect(cm.Data).To(Equal(map[string]string{"tag": "1.2.0", "made": "tested"}), "not the templates at the tip of the branch")

		By("refusing a configuration that names no commit")
		fetcher.files["projects/"+id+"/apps/api/dev/release.yaml"] = "image:\n  tag: \"1.2.0\"\n"
		got = reconcile()
		Expect(meta.FindStatusCondition(got.Status.Conditions, ConditionReady).Reason).To(Equal("NoVersion"))

		By("refusing the folder of another project")
		got.Spec.Source.Values.Path = "projects/other/apps/api"
		Expect(k8sClient.Update(ctx, got)).To(Succeed())
		got = reconcile()
		Expect(meta.FindStatusCondition(got.Status.Conditions, ConditionReady).Reason).To(Equal("ProjectDenied"))
	})
})

var _ = Describe("Pipeline following templates", func() {
	ctx := context.Background()

	It("writes to the first stage the commit that changed the folder, and leaves a chosen version alone", func() {
		id, first, second := "follow", strings.Repeat("1", 40), strings.Repeat("2", 40)
		release := "image:\n  tag: \"1.0.0\"\ntemplates:\n  revision: " + first + "\n"
		template := func(v string) map[string]string { return map[string]string{"proacd/cm.yaml": v} }
		repo := &fakePromoter{
			fakeFetcher: fakeFetcher{sha: first, files: template("one"), commits: map[string]map[string]string{first: template("one")}},
			branches:    map[string]bool{},
		}
		repo.files[releaseOf("follow", "dev")] = release

		Expect(EnsureProjectNamespace(ctx, k8sClient, id)).To(Succeed())
		project := &gitopsv1alpha1.Project{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: "default"}, Spec: gitopsv1alpha1.ProjectSpec{SourceRepositories: []string{"*"}}}
		config := &gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Name: id + "-config", Namespace: "default", Annotations: map[string]string{configrepo.Annotation: "true"}}, Spec: gitopsv1alpha1.RepositorySpec{URL: "https://example.com/config.git"}}
		code := &gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Name: id + "-code", Namespace: "default"}, Spec: gitopsv1alpha1.RepositorySpec{URL: "https://example.com/code.git"}}
		environment := &gitopsv1alpha1.Environment{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: ProjectNamespace(id)}, Spec: gitopsv1alpha1.EnvironmentSpec{Project: id, Cluster: InClusterName, Namespace: "default"}}
		pipeline := &gitopsv1alpha1.Pipeline{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: ProjectNamespace(id)}, Spec: gitopsv1alpha1.PipelineSpec{
			Project: id, Repository: config.Name,
			Templates: &gitopsv1alpha1.TemplatesWatch{Repository: code.Name, Path: "proacd"},
			Stages:    []gitopsv1alpha1.Stage{{Name: "dev", Environment: id, Path: releaseOf(id, "dev")}},
		}}
		for _, o := range []client.Object{project, config, code, environment, pipeline} {
			Expect(k8sClient.Create(ctx, o)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, o) })
		}
		now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
		r := &PipelineReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Git: repo, Now: func() time.Time { return now }}
		key := types.NamespacedName{Namespace: pipeline.Namespace, Name: id}
		reconcile := func() *gitopsv1alpha1.Pipeline {
			now = now.Add(time.Hour)
			_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
			got := &gitopsv1alpha1.Pipeline{}
			Expect(k8sClient.Get(ctx, key, got)).To(Succeed())
			return got
		}

		got := reconcile()
		Expect(got.Status.Templates.Message).To(BeEmpty())
		Expect(got.Status.Templates.Revision).To(Equal(first))
		Expect(repo.pushes).To(BeEmpty())

		By("a commit that leaves the folder as it was")
		repo.sha = second
		reconcile()
		Expect(repo.pushes).To(BeEmpty())

		By("a commit that changes the folder")
		repo.files["proacd/cm.yaml"] = "two"
		got = reconcile()
		Expect(got.Status.Templates.Revision).To(Equal(second), got.Status.Templates.Message)
		Expect(repo.result[releaseOf(id, "dev")]).To(ContainSubstring(second))
		Expect(repo.pushes).To(HaveLen(1))

		By("a person going back to the earlier version")
		repo.files[releaseOf(id, "dev")] = release
		reconcile()
		Expect(repo.pushes).To(HaveLen(1))
	})
})
