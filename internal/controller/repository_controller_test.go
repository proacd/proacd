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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	reconcile "sigs.k8s.io/controller-runtime"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/git"
)

type fakeGit struct {
	err  error
	seen git.Options
}

func (f *fakeGit) Check(_ context.Context, o git.Options) error {
	f.seen = o
	return f.err
}

var _ = Describe("Repository Controller", func() {
	ctx := context.Background()

	reconcileRepo := func(name string, g *fakeGit) *gitopsv1alpha1.Repository {
		r := &RepositoryReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Git: g}
		key := types.NamespacedName{Name: name, Namespace: "default"}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		got := &gitopsv1alpha1.Repository{}
		Expect(k8sClient.Get(ctx, key, got)).To(Succeed())
		return got
	}

	create := func(name string, spec gitopsv1alpha1.RepositorySpec) {
		repo := &gitopsv1alpha1.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
			Spec:       spec,
		}
		Expect(k8sClient.Create(ctx, repo)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, repo)).To(Succeed()) })
	}

	It("marks a reachable repository as Ready", func() {
		create("repo-ok", gitopsv1alpha1.RepositorySpec{URL: "https://example.com/a.git"})
		got := reconcileRepo("repo-ok", &fakeGit{})

		cond := meta.FindStatusCondition(got.Status.Conditions, ConditionReady)
		Expect(cond).NotTo(BeNil())
		Expect(cond.Status).To(Equal(metav1.ConditionTrue))
		Expect(got.Status.LastCheck).NotTo(BeNil())
	})

	It("reports an unreachable repository", func() {
		create("repo-down", gitopsv1alpha1.RepositorySpec{URL: "https://example.com/b.git"})
		got := reconcileRepo("repo-down", &fakeGit{err: errors.New("connection refused")})

		cond := meta.FindStatusCondition(got.Status.Conditions, ConditionReady)
		Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		Expect(cond.Reason).To(Equal("Unreachable"))
		Expect(cond.Message).To(ContainSubstring("connection refused"))
	})

	It("passes the credentials from the Secret to the Git client", func() {
		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "repo-creds", Namespace: "default"},
			StringData: map[string]string{"username": "bot", "token": "s3cret"},
		}
		Expect(k8sClient.Create(ctx, secret)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, secret)).To(Succeed()) })

		create("repo-auth", gitopsv1alpha1.RepositorySpec{
			URL:       "https://example.com/c.git",
			SecretRef: &gitopsv1alpha1.SecretReference{Name: "repo-creds"},
		})
		g := &fakeGit{}
		reconcileRepo("repo-auth", g)

		Expect(g.seen.Auth).NotTo(BeNil())
		Expect(g.seen.Auth.Username).To(Equal("bot"))
		Expect(g.seen.Auth.Token).To(Equal("s3cret"))
	})

	It("waits for a Secret that is created a little late", func() {
		secretLookups, secretLookupDelay = 20, 50*time.Millisecond
		DeferCleanup(func() { secretLookups, secretLookupDelay = 5, 2*time.Second })
		create("repo-late", gitopsv1alpha1.RepositorySpec{
			URL:       "https://example.com/late.git",
			SecretRef: &gitopsv1alpha1.SecretReference{Name: "late-creds"},
		})
		go func() {
			defer GinkgoRecover()
			time.Sleep(200 * time.Millisecond)
			Expect(k8sClient.Create(ctx, &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "late-creds", Namespace: "default"},
				Data:       map[string][]byte{"token": []byte("t")},
			})).To(Succeed())
		}()
		g := &fakeGit{}
		got := reconcileRepo("repo-late", g)

		Expect(meta.FindStatusCondition(got.Status.Conditions, ConditionReady).Status).To(Equal(metav1.ConditionTrue))
		Expect(g.seen.Auth.Token).To(Equal("t"))
	})

	It("fails when the referenced Secret does not exist", func() {
		secretLookups, secretLookupDelay = 3, 10*time.Millisecond
		DeferCleanup(func() { secretLookups, secretLookupDelay = 5, 2*time.Second })
		create("repo-nosecret", gitopsv1alpha1.RepositorySpec{
			URL:       "https://example.com/d.git",
			SecretRef: &gitopsv1alpha1.SecretReference{Name: "missing"},
		})
		got := reconcileRepo("repo-nosecret", &fakeGit{})

		cond := meta.FindStatusCondition(got.Status.Conditions, ConditionReady)
		Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		Expect(cond.Message).To(ContainSubstring("not found"))
	})

	It("does not support OCI repositories yet", func() {
		create("repo-oci", gitopsv1alpha1.RepositorySpec{URL: "oci://example.com/x", Type: "oci"})
		got := reconcileRepo("repo-oci", &fakeGit{})

		cond := meta.FindStatusCondition(got.Status.Conditions, ConditionReady)
		Expect(cond.Status).To(Equal(metav1.ConditionUnknown))
		Expect(cond.Reason).To(Equal("UnsupportedType"))
	})
})
