package controller

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/imageupdate"
)

func TestRegistryCredentialOnlyForAllowedProjects(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = gitopsv1alpha1.AddToScheme(scheme)
	config, _ := imageupdate.DockerConfig("registry.acme.dev", imageupdate.Credential{Username: "u", Password: "made-up"})
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&gitopsv1alpha1.Registry{
			ObjectMeta: metav1.ObjectMeta{Name: "acme", Namespace: HubNamespace},
			Spec:       gitopsv1alpha1.RegistrySpec{Host: "Registry.Acme.dev", Projects: []string{"shop"}, SecretRef: gitopsv1alpha1.SecretReference{Name: "acme-cred"}},
		},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "acme-cred", Namespace: HubNamespace}, Data: map[string][]byte{corev1.DockerConfigJsonKey: config}},
	).Build()
	r := &PipelineReconciler{Client: c}

	for _, tc := range []struct{ project, host, want string }{
		{"shop", "registry.acme.dev", "made-up"},
		{"other", "registry.acme.dev", ""},
		{"shop", "evil.example", ""},
	} {
		got, err := r.registryCredential(t.Context(), tc.project, tc.host)
		if err != nil || got.Password != tc.want {
			t.Errorf("project %s, host %s: got a password of %d characters, err %v", tc.project, tc.host, len(got.Password), err)
		}
	}
}
