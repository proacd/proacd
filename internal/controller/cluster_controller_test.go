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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/tunnel"
)

type fakeAgents struct{ info map[tunnel.Key]tunnel.Info }

func (f *fakeAgents) Connected(k tunnel.Key) (tunnel.Info, bool) { i, ok := f.info[k]; return i, ok }
func (f *fakeAgents) Events() <-chan tunnel.Key                  { return nil }

var _ = Describe("Cluster Controller", func() {
	const ns = "default"
	ctx := context.Background()

	create := func(name string, spec gitopsv1alpha1.ClusterSpec) types.NamespacedName {
		c := &gitopsv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Spec: spec}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, c)
			_ = k8sClient.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name + "-agent-token", Namespace: ns}})
			_ = k8sClient.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name + "-own", Namespace: ns}})
		})
		return types.NamespacedName{Namespace: ns, Name: name}
	}
	reconcile := func(r *ClusterReconciler, n types.NamespacedName) *gitopsv1alpha1.Cluster {
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: n})
		Expect(err).NotTo(HaveOccurred())
		var got gitopsv1alpha1.Cluster
		Expect(k8sClient.Get(ctx, n, &got)).To(Succeed())
		return &got
	}

	It("creates a token and shows the cluster as disconnected until the agent connects", func() {
		n := create("dev", gitopsv1alpha1.ClusterSpec{DisplayName: "Development"})
		agents := &fakeAgents{info: map[tunnel.Key]tunnel.Info{}}
		r := &ClusterReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Agents: agents}

		got := reconcile(r, n)
		var secret corev1.Secret
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "dev-agent-token"}, &secret)).To(Succeed())
		Expect(secret.Data["token"]).To(HaveLen(64))
		Expect(metav1.IsControlledBy(&secret, got)).To(BeTrue())
		Expect(got.Status.Connected).To(BeFalse())
		Expect(meta.IsStatusConditionFalse(got.Status.Conditions, ConditionReady)).To(BeTrue())

		By("keeping the same token on the next reconcile")
		token := string(secret.Data["token"])
		reconcile(r, n)
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "dev-agent-token"}, &secret)).To(Succeed())
		Expect(string(secret.Data["token"])).To(Equal(token))

		By("connecting the agent")
		seen := time.Now().Truncate(time.Second)
		agents.info[tunnel.Key{Namespace: ns, Name: "dev"}] = tunnel.Info{AgentVersion: "v0.1.0", KubernetesVersion: "v1.36.0", LastSeen: seen}
		got = reconcile(r, n)
		Expect(got.Status.Connected).To(BeTrue())
		Expect(got.Status.AgentVersion).To(Equal("v0.1.0"))
		Expect(got.Status.KubernetesVersion).To(Equal("v1.36.0"))
		Expect(got.Status.LastHeartbeat.Time).To(BeTemporally("~", seen, time.Second))
		Expect(meta.IsStatusConditionTrue(got.Status.Conditions, ConditionReady)).To(BeTrue())

		By("disconnecting the agent")
		delete(agents.info, tunnel.Key{Namespace: ns, Name: "dev"})
		Expect(reconcile(r, n).Status.Connected).To(BeFalse())
	})

	It("uses a Secret the user provides and never creates it", func() {
		n := create("prod", gitopsv1alpha1.ClusterSpec{
			AgentTokenSecretRef: &gitopsv1alpha1.SecretReference{Name: "prod-own", Key: "k"},
		})
		r := &ClusterReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}

		got := reconcile(r, n)
		cond := meta.FindStatusCondition(got.Status.Conditions, ConditionReady)
		Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		Expect(cond.Reason).To(Equal("TokenUnavailable"))
		err := k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "prod-own"}, &corev1.Secret{})
		Expect(err).To(HaveOccurred())

		Expect(k8sClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "prod-own", Namespace: ns},
			Data:       map[string][]byte{"k": []byte("s3cret")},
		})).To(Succeed())
		got = reconcile(r, n)
		Expect(meta.FindStatusCondition(got.Status.Conditions, ConditionReady).Reason).To(Equal("AgentDisconnected"))
	})

	It("accepts only the token of the cluster that is connecting", func() {
		n := create("stage", gitopsv1alpha1.ClusterSpec{})
		r := &ClusterReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		reconcile(r, n)

		var secret corev1.Secret
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: "stage-agent-token"}, &secret)).To(Succeed())
		token := string(secret.Data["token"])

		verify := NewTokenVerifier(k8sClient)
		key := tunnel.Key{Namespace: ns, Name: "stage"}
		Expect(verify(ctx, key, token)).To(BeTrue())
		Expect(verify(ctx, key, token+"x")).To(BeFalse())
		Expect(verify(ctx, key, "")).To(BeFalse())
		Expect(verify(ctx, tunnel.Key{Namespace: ns, Name: "unknown"}, token)).To(BeFalse())
		Expect(verify(ctx, tunnel.Key{Namespace: "other", Name: "stage"}, token)).To(BeFalse())
	})
})
