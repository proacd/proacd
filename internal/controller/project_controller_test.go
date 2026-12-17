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
	ctrl "sigs.k8s.io/controller-runtime"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

var _ = Describe("Project Controller", func() {
	ctx := context.Background()

	reconcileProject := func(name string) *gitopsv1alpha1.Project {
		key := types.NamespacedName{Name: name, Namespace: "default"}
		r := &ProjectReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		got := &gitopsv1alpha1.Project{}
		Expect(k8sClient.Get(ctx, key, got)).To(Succeed())
		return got
	}
	createProject := func(name string) {
		p := &gitopsv1alpha1.Project{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}}
		Expect(k8sClient.Create(ctx, p)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, p) })
	}

	It("makes the namespace of a project, once", func() {
		createProject("shop-ns")
		p := reconcileProject("shop-ns")
		Expect(p.Status.Namespace).To(Equal("proj-shop-ns"))
		Expect(meta.IsStatusConditionTrue(p.Status.Conditions, ConditionReady)).To(BeTrue())

		var ns corev1.Namespace
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "proj-shop-ns"}, &ns)).To(Succeed())
		Expect(ns.Labels).To(HaveKeyWithValue(LabelProject, "shop-ns"))

		// Reconciling again changes nothing.
		Expect(meta.IsStatusConditionTrue(reconcileProject("shop-ns").Status.Conditions, ConditionReady)).To(BeTrue())
	})

	It("does not take over a namespace that ProaCD did not make", func() {
		taken := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "proj-taken"}}
		Expect(k8sClient.Create(ctx, taken)).To(Succeed())
		createProject("taken")
		p := reconcileProject("taken")
		c := meta.FindStatusCondition(p.Status.Conditions, ConditionReady)
		Expect(c.Status).To(Equal(metav1.ConditionFalse))
		Expect(c.Reason).To(Equal("NamespaceError"))
		Expect(p.Status.Namespace).To(BeEmpty())
	})
})
