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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
)

var _ = Describe("User Controller", func() {
	const namespace = "default"
	ctx := context.Background()
	reconciler := func() *UserReconciler {
		return &UserReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
	}
	reconcileUser := func(name string) {
		_, err := reconciler().Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: namespace, Name: name}})
		Expect(err).NotTo(HaveOccurred())
	}
	ready := func(name string) *metav1.Condition {
		var u gitopsv1alpha1.User
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &u)).To(Succeed())
		return meta.FindStatusCondition(u.Status.Conditions, ConditionReady)
	}
	create := func(u *gitopsv1alpha1.User) {
		u.Namespace = namespace
		Expect(k8sClient.Create(ctx, u)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, u) })
	}

	It("creates a random password for a user that has none", func() {
		create(&gitopsv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "gen"}, Spec: gitopsv1alpha1.UserSpec{Groups: []string{"nginx-devs"}}})
		reconcileUser("gen")

		var secret corev1.Secret
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: "gen-password"}, &secret)).To(Succeed())
		Expect(len(secret.Data["password"])).To(BeNumerically(">=", auth.MinPasswordLength))
		Expect(secret.OwnerReferences).To(HaveLen(1))
		Expect(ready("gen").Status).To(Equal(metav1.ConditionTrue))

		By("keeping the password on the next pass")
		before := string(secret.Data["password"])
		reconcileUser("gen")
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: "gen-password"}, &secret)).To(Succeed())
		Expect(string(secret.Data["password"])).To(Equal(before))
	})

	It("uses the Secret you provide, and says when it is not usable", func() {
		create(&gitopsv1alpha1.User{
			ObjectMeta: metav1.ObjectMeta{Name: "own"},
			Spec:       gitopsv1alpha1.UserSpec{PasswordSecretRef: &gitopsv1alpha1.SecretReference{Name: "own-pw", Key: "pw"}},
		})
		reconcileUser("own")
		Expect(ready("own").Status).To(Equal(metav1.ConditionFalse))
		Expect(ready("own").Message).To(ContainSubstring("was not found"))

		pw := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "own-pw", Namespace: namespace}, StringData: map[string]string{"pw": "short"}}
		Expect(k8sClient.Create(ctx, pw)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, pw) })
		reconcileUser("own")
		Expect(ready("own").Message).To(ContainSubstring("at least"))

		pw.StringData = map[string]string{"pw": "long-enough-password"}
		Expect(k8sClient.Update(ctx, pw)).To(Succeed())
		reconcileUser("own")
		Expect(ready("own").Status).To(Equal(metav1.ConditionTrue))

		By("never creating a Secret of its own")
		var generated corev1.Secret
		err := k8sClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: "own-password"}, &generated)
		Expect(err).To(HaveOccurred())
	})

	It("reports a disabled user as not ready", func() {
		create(&gitopsv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "off"}, Spec: gitopsv1alpha1.UserSpec{Disabled: true}})
		reconcileUser("off")
		Expect(ready("off").Status).To(Equal(metav1.ConditionFalse))
		Expect(ready("off").Reason).To(Equal("Disabled"))
	})

	It("creates the administrator only when there are no users", func() {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "fresh-hub"}}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())

		created, err := EnsureAdminUser(ctx, k8sClient, "fresh-hub")
		Expect(err).NotTo(HaveOccurred())
		Expect(created).To(BeTrue())
		var admin gitopsv1alpha1.User
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: "fresh-hub", Name: AdminUserName}, &admin)).To(Succeed())
		Expect(admin.Spec.Groups).To(ConsistOf(auth.AdminGroup))

		By("leaving it alone, and not bringing it back once it is deleted")
		created, err = EnsureAdminUser(ctx, k8sClient, "fresh-hub")
		Expect(err).NotTo(HaveOccurred())
		Expect(created).To(BeFalse())
		other := &gitopsv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "fresh-hub"}}
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		Expect(k8sClient.Delete(ctx, &admin)).To(Succeed())
		created, err = EnsureAdminUser(ctx, k8sClient, "fresh-hub")
		Expect(err).NotTo(HaveOccurred())
		Expect(created).To(BeFalse())
	})
})
