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
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

const hubUser = "system:serviceaccount:proacd-system:proacd-controller-manager"

var _ = Describe("Approval admission policy", func() {
	const (
		approve  = ApprovalAnnotationPrefix + "prod"
		approver = ApproverAnnotationPrefix + "prod"
	)

	// The policy runs in an API server of its own: it must not leak into the other specs, which
	// approve as an administrator, and the shared one may take long to enforce a new policy.
	var (
		cfg   *rest.Config
		admin client.Client
	)

	startAPIServer := func() {
		env := &envtest.Environment{
			CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
			ErrorIfCRDPathMissing: true,
		}
		if dir := getFirstFoundEnvTestBinaryDir(); dir != "" {
			env.BinaryAssetsDirectory = dir
		}
		var err error
		cfg, err = env.Start()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(env.Stop)
		admin, err = client.New(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
	}

	// as returns a client that the API server sees as the given user. The user is allowed to do
	// anything by RBAC, so that only the admission policy decides.
	as := func(user string) client.Client {
		c := rest.CopyConfig(cfg)
		c.Impersonate = rest.ImpersonationConfig{UserName: user, Groups: []string{"system:masters"}}
		cl, err := client.New(c, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		return cl
	}

	// installPolicy applies the manifests that ship in config/policy.
	installPolicy := func() {
		for _, file := range []string{"approval_policy.yaml", "sync_policy.yaml"} {
			raw, err := os.ReadFile(filepath.Join("..", "..", "config", "policy", file))
			Expect(err).NotTo(HaveOccurred())
			for doc := range strings.SplitSeq(string(raw), "\n---\n") {
				u := &unstructured.Unstructured{}
				Expect(yaml.Unmarshal([]byte(doc), &u.Object)).To(Succeed())
				Expect(admin.Create(ctx, u)).To(Succeed())
			}
		}
	}

	newPipeline := func(name string, annotations map[string]string) *gitopsv1alpha1.Pipeline {
		return &gitopsv1alpha1.Pipeline{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", Annotations: annotations},
			Spec: gitopsv1alpha1.PipelineSpec{
				Project: "p", Repository: "r", Files: []string{"image.yaml"},
				Stages: []gitopsv1alpha1.Stage{{Name: "dev", Environment: "e1", Path: "envs/dev"}, {Name: "prod", Environment: "e2", Path: "envs/prod"}},
			},
		}
	}

	annotate := func(cl client.Client, name string, mutate func(map[string]string)) error {
		p := &gitopsv1alpha1.Pipeline{}
		if err := cl.Get(ctx, types.NamespacedName{Name: name, Namespace: "default"}, p); err != nil {
			return err
		}
		if p.Annotations == nil {
			p.Annotations = map[string]string{}
		}
		mutate(p.Annotations)
		return cl.Update(ctx, p)
	}

	It("lets only the hub grant an approval", func() {
		startAPIServer()
		installPolicy()
		p := newPipeline("policy-check", nil)
		Expect(admin.Create(ctx, p)).To(Succeed())

		someone := as("rita@example.com")

		By("rejecting a person who edits the Pipeline and sets the approval themselves")
		Eventually(func() error {
			return annotate(someone, p.Name, func(a map[string]string) { a[approve] = "abc123" })
		}, 20*time.Second, 250*time.Millisecond).Should(MatchError(ContainSubstring("not allowed")))
		err := annotate(someone, p.Name, func(a map[string]string) { a[approver] = "ceo@example.com" })
		Expect(apierrors.IsForbidden(err)).To(BeTrue(), "forging the approver is as bad as forging the approval: %v", err)

		By("rejecting a cluster admin as well: only the hub is let through")
		err = annotate(admin, p.Name, func(a map[string]string) { a[approve] = "abc123" })
		Expect(apierrors.IsForbidden(err)).To(BeTrue(), "%v", err)

		By("rejecting a Pipeline created with an approval")
		forged := newPipeline("policy-forged", map[string]string{approve: "abc123"})
		Expect(apierrors.IsForbidden(someone.Create(ctx, forged))).To(BeTrue())

		By("letting the hub grant the approval and record who approved")
		Expect(annotate(as(hubUser), p.Name, func(a map[string]string) {
			a[approve] = "abc123"
			a[approver] = "rita@example.com"
		})).To(Succeed())

		By("letting people change other annotations while an approval is in place")
		Expect(annotate(someone, p.Name, func(a map[string]string) { a["team"] = "payments" })).To(Succeed())

		By("rejecting a change to the granted approval")
		err = annotate(someone, p.Name, func(a map[string]string) { a[approve] = "other" })
		Expect(apierrors.IsForbidden(err)).To(BeTrue(), "%v", err)

		By("letting anyone who can edit revoke it")
		Expect(annotate(someone, p.Name, func(a map[string]string) {
			delete(a, approve)
			delete(a, approver)
		})).To(Succeed())
	})

	It("lets only the hub request a manual sync", func() {
		startAPIServer()
		installPolicy()
		app := &gitopsv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: "sync-check", Namespace: "default"},
			Spec: gitopsv1alpha1.ApplicationSpec{
				Project: "p", Source: gitopsv1alpha1.ApplicationSource{Repository: "r"},
				Destination: gitopsv1alpha1.ApplicationDestination{Cluster: "in-cluster", Namespace: "default"},
			},
		}
		Expect(admin.Create(ctx, app)).To(Succeed())

		request := func(cl client.Client, mutate func(map[string]string)) error {
			a := &gitopsv1alpha1.Application{}
			if err := cl.Get(ctx, types.NamespacedName{Name: app.Name, Namespace: "default"}, a); err != nil {
				return err
			}
			if a.Annotations == nil {
				a.Annotations = map[string]string{}
			}
			mutate(a.Annotations)
			return cl.Update(ctx, a)
		}
		someone := as("rita@example.com")

		By("rejecting a person, and an administrator, who set the annotation directly")
		Eventually(func() error {
			return request(someone, func(a map[string]string) { a[AnnotationSync] = "true" })
		}, 20*time.Second, 250*time.Millisecond).Should(MatchError(ContainSubstring("not allowed")))
		Expect(apierrors.IsForbidden(request(admin, func(a map[string]string) { a[AnnotationSync] = "true" }))).To(BeTrue())

		By("letting the hub request it, and everyone change other annotations or take the request back")
		Expect(request(as(hubUser), func(a map[string]string) { a[AnnotationSync] = "true" })).To(Succeed())
		Expect(request(someone, func(a map[string]string) { a["team"] = "payments" })).To(Succeed())
		Expect(request(someone, func(a map[string]string) { delete(a, AnnotationSync) })).To(Succeed())
	})
})
