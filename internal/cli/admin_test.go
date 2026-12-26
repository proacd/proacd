package cli

import (
	"bytes"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

func TestAdminPassword(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = gitopsv1alpha1.AddToScheme(scheme)
	admin := &gitopsv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Namespace: "proacd-system", Name: "admin"}}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "proacd-system", Name: "admin-password"},
		Data:       map[string][]byte{"password": []byte("made-up-for-the-test")},
	}
	run := func(objects []client.Object, args ...string) (string, error) {
		var out, errOut bytes.Buffer
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
		e := &Env{Out: &out, Err: &errOut, Cluster: func(string, string) (client.Reader, string, error) { return c, "my-cluster", nil }}
		cmd := NewRootCommand(e, "test")
		cmd.SetArgs(append([]string{"admin", "password"}, args...))
		err := cmd.ExecuteContext(t.Context())
		return out.String(), err
	}

	out, err := run([]client.Object{admin, secret})
	if err != nil || out != "made-up-for-the-test\n" {
		t.Fatalf("out = %q, err = %v: want the password alone", out, err)
	}
	if _, err := run([]client.Object{admin, secret}, "-n", "elsewhere"); err == nil || !strings.Contains(err.Error(), "there is no user admin") {
		t.Fatalf("err = %v: want it to say there is no admin there", err)
	}
	if _, err := run([]client.Object{admin}); err == nil || !strings.Contains(err.Error(), "Secret admin-password") {
		t.Fatalf("err = %v: want it to name the missing Secret", err)
	}
}
