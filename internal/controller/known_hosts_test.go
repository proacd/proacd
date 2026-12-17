package controller

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/git"
)

func TestLoadGitAuthAddsTheHubKnownHostsToSSHRepositories(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = gitopsv1alpha1.AddToScheme(scheme)
	hub := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: git.KnownHostsConfigMap, Namespace: "proacd-system"},
		Data:       map[string]string{"known_hosts": "git.acme.dev ssh-ed25519 AAAA"},
	}
	key := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "deploy", Namespace: "default"}, Data: map[string][]byte{"ssh-privatekey": []byte("k")}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(hub, key).Build()
	KnownHostsNamespace = "proacd-system"
	t.Cleanup(func() { KnownHostsNamespace = "" })
	load := func(url string, secret bool) *git.Auth {
		repo := &gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Namespace: "default"}, Spec: gitopsv1alpha1.RepositorySpec{URL: url}}
		if secret {
			repo.Spec.SecretRef = &gitopsv1alpha1.SecretReference{Name: "deploy"}
		}
		a, err := LoadGitAuth(context.Background(), c, repo)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	if a := load("git@git.acme.dev:x/y.git", true); a.HubKnownHosts != "git.acme.dev ssh-ed25519 AAAA" || a.SSHPrivateKey != "k" {
		t.Fatalf("with a key: %+v", a)
	}
	if a := load("ssh://git@github.com/x/y.git", false); a == nil || a.HubKnownHosts == "" {
		t.Fatalf("an SSH address always gets the hub host keys: %+v", a)
	}
	if a := load("https://github.com/x/y.git", false); a != nil {
		t.Fatalf("a public https address has no credentials: %+v", a)
	}
	if a := load("https://git.acme.dev/x.git", true); a.HubKnownHosts != "" {
		t.Fatalf("https does not need host keys: %+v", a)
	}
}
