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
	"net/http/httptest"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"

	"github.com/proacd/proacd/internal/tunnel"
)

var _ = Describe("HubResolver", func() {
	It("reaches the API server of a cluster through its agent", func() {
		ctx, cancel := context.WithCancel(context.Background())
		DeferCleanup(cancel)

		hub := tunnel.NewHub(func(_ context.Context, k tunnel.Key, token string) bool {
			return k == tunnel.Key{Namespace: "default", Name: "remote"} && token == "t"
		})
		srv := httptest.NewServer(hub)
		DeferCleanup(srv.Close)

		transport, err := rest.TransportFor(cfg)
		Expect(err).NotTo(HaveOccurred())
		agent := &tunnel.Agent{
			HubURL: srv.URL, Namespace: "default", Cluster: "remote", Token: "t",
			APIServer: cfg.Host, Transport: transport, Version: "test", Log: logr.Discard(),
		}
		go func() { _ = agent.Run(ctx) }()

		local, err := NewInClusterResolver(cfg, k8sClient.RESTMapper())
		Expect(err).NotTo(HaveOccurred())
		resolver := &HubResolver{Local: local, Hub: hub}

		By("failing while the agent is not connected")
		_, err = resolver.Resolve(ctx, "default", "other")
		Expect(err).To(HaveOccurred())

		Eventually(func() error {
			_, err := resolver.Resolve(ctx, "default", "remote")
			return err
		}, 5*time.Second, 50*time.Millisecond).Should(Succeed())

		target, err := resolver.Resolve(ctx, "default", "remote")
		Expect(err).NotTo(HaveOccurred())

		By("mapping kinds and applying an object through the tunnel")
		mapping, err := target.Mapper.RESTMapping(schema.GroupKind{Kind: "ConfigMap"}, "v1")
		Expect(err).NotTo(HaveOccurred())

		obj := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]any{"name": "via-agent", "namespace": "default"},
			"data":     map[string]any{"k": "v"},
		}}
		_, err = target.Dynamic.Resource(mapping.Resource).Namespace("default").Apply(ctx, "via-agent", obj, metav1.ApplyOptions{FieldManager: "proacd", Force: true})
		Expect(err).NotTo(HaveOccurred())

		var cm corev1.ConfigMap
		Expect(k8sClient.Get(ctx, clientKey("default", "via-agent"), &cm)).To(Succeed())
		Expect(cm.Data).To(HaveKeyWithValue("k", "v"))
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, &cm) })

		By("still resolving the local cluster without an agent")
		_, err = resolver.Resolve(ctx, "default", InClusterName)
		Expect(err).NotTo(HaveOccurred())
	})
})

func clientKey(namespace, name string) types.NamespacedName {
	return types.NamespacedName{Namespace: namespace, Name: name}
}
