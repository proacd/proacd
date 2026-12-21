package addons

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/proacd/proacd/internal/render"
)

// The chart is what the project published: this is the digest its repository lists for version 2.15.0.
func TestTheChartIsTheOneTheProjectPublished(t *testing.T) {
	sum := sha256.Sum256(externalSecretsChart)
	if got, want := hex.EncodeToString(sum[:]), "ed94d41cc67e392ea45e370345eb491b0fdc21387f1aaaefcf8e2e6c85089e1d"; got != want {
		t.Fatalf("sha256 = %s, want %s", got, want)
	}
}

func TestExternalSecretsRenders(t *testing.T) {
	objs, err := Render(t.Context(), ExternalSecrets, render.ClusterInfo{})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	var crds int
	for _, o := range objs {
		kinds[o.GetKind()]++
		if o.GetKind() == "CustomResourceDefinition" {
			crds++
		}
		if ns := o.GetNamespace(); ns != "" && ns != ExternalSecretsNamespace {
			t.Errorf("%s %s is in namespace %q", o.GetKind(), o.GetName(), ns)
		}
	}
	if crds < 10 || kinds["Deployment"] < 2 || kinds["ClusterRole"] == 0 {
		t.Errorf("kinds = %v", kinds)
	}
	if _, err := Render(t.Context(), "nope", render.ClusterInfo{}); err == nil {
		t.Error("an unknown add-on rendered")
	}
}
