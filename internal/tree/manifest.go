package tree

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/controller"
)

// ErrNotInTree is returned for an object the application does not run: it is not read, whatever the cluster holds.
var ErrNotInTree = errors.New("the application does not run that object")

// ErrNotFound is returned for an object of the tree that is no longer in the cluster.
var ErrNotFound = errors.New("the object is not in the cluster")

// masked replaces the values of a Secret.
const masked = "<hidden by ProaCD>"

// Contains tells whether the tree holds the object.
func Contains(nodes []*Node, ref gitopsv1alpha1.ResourceRef) bool {
	for _, n := range nodes {
		if n.Group == ref.Group && n.Kind == ref.Kind && n.Namespace == ref.Namespace && n.Name == ref.Name {
			return true
		}
		if Contains(n.Children, ref) {
			return true
		}
	}
	return false
}

// Manifest reads one object of the application as it is in the cluster, as YAML. Only objects of the
// application's tree can be read. The values of a Secret are hidden, and so is the bookkeeping of
// the API server (managedFields), which is noise to a person.
func Manifest(ctx context.Context, target *controller.TargetCluster, roots []gitopsv1alpha1.ResourceRef, ref gitopsv1alpha1.ResourceRef) ([]byte, error) {
	nodes, err := Build(ctx, target, roots)
	if err != nil {
		return nil, err
	}
	if !Contains(nodes, ref) {
		return nil, ErrNotInTree
	}
	mapping, err := target.Mapper.RESTMapping(schema.GroupKind{Group: ref.Group, Kind: ref.Kind}, ref.Version)
	if err != nil {
		return nil, ErrNotFound //nolint:nilerr // a kind that is not served has no object
	}
	res := target.Dynamic.Resource(mapping.Resource)
	var obj *unstructured.Unstructured
	if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
		obj, err = res.Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	} else {
		obj, err = res.Get(ctx, ref.Name, metav1.GetOptions{})
	}
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s %s: %w", ref.Kind, ref.Name, err)
	}
	return Clean(obj)
}

// Clean is what a person should see of an object: no managedFields, no Secret values.
func Clean(obj *unstructured.Unstructured) ([]byte, error) {
	obj = obj.DeepCopy()
	unstructured.RemoveNestedField(obj.Object, "metadata", "managedFields")
	if obj.GetKind() == kindSecret && obj.GetAPIVersion() == "v1" {
		for _, field := range []string{"data", "stringData"} {
			if m, found, _ := unstructured.NestedMap(obj.Object, field); found {
				for k := range m {
					m[k] = masked
				}
				_ = unstructured.SetNestedMap(obj.Object, m, field)
			}
		}
		// The last-applied annotation holds the Secret as it was sent.
		unstructured.RemoveNestedField(obj.Object, "metadata", "annotations", "kubectl.kubernetes.io/last-applied-configuration")
	}
	return yaml.Marshal(obj.Object)
}
