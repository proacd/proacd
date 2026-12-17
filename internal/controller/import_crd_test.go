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
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/proacd/proacd/internal/importer"
)

const importedFromArgo = `
apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata: {name: imported-shop, namespace: argocd}
spec:
  description: Online shop
  sourceRepos: ["https://github.com/acme/imported-cfg.git"]
  destinations:
  - {server: "https://kubernetes.default.svc", namespace: "*"}
  clusterResourceWhitelist: [{group: "", kind: Namespace}]
  roles:
  - name: developer
    groups: [shop-devs]
    policies:
    - p, proj:imported-shop:developer, applications, get, imported-shop/*, allow
    - p, proj:imported-shop:developer, applications, sync, imported-shop/*, allow
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: imported-web, namespace: argocd}
spec:
  project: imported-shop
  source:
    repoURL: https://github.com/acme/imported-cfg.git
    path: apps/web
    helm: {releaseName: web, valueFiles: [values-prod.yaml]}
  destination: {server: "https://kubernetes.default.svc", namespace: shop}
  syncPolicy: {automated: {prune: true, selfHeal: true}}
`

var _ = Describe("Imported ArgoCD resources", func() {
	It("are accepted by the CRDs and keep their meaning", func() {
		ctx := context.Background()
		docs, err := importer.Parse(strings.NewReader(importedFromArgo))
		Expect(err).NotTo(HaveOccurred())
		res := importer.Convert(docs, importer.Options{Namespace: "default"}) // the hub lives in default in these tests
		Expect(res.HasErrors()).To(BeFalse(), "%v", res.Findings)
		Expect(res.Objects).To(HaveLen(3)) // repository, project, application

		for _, o := range res.Objects {
			if ns := o.GetNamespace(); ns != "default" {
				// An application goes to the namespace of its project.
				Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})).To(Succeed())
			}
			Expect(k8sClient.Create(ctx, o)).To(Succeed(), "creating %s/%s", o.GetObjectKind().GroupVersionKind().Kind, o.GetName())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, o) })
		}
	})
})
