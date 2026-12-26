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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

// RegistrySpec defines a private container registry and who may use its credential.
type RegistrySpec struct {
	// host is the address of the registry as it starts an image name, such as registry.gitlab.com.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:Pattern=`^[a-zA-Z0-9.\-]+(:[0-9]{1,5})?$`
	// +required
	Host string `json:"host"`

	// projects are the projects whose pipelines may use this credential. None may when it is empty.
	// +listType=set
	// +optional
	Projects []string `json:"projects,omitempty"`

	// secretRef names the Secret, of type kubernetes.io/dockerconfigjson, that holds the credential.
	// +required
	SecretRef SecretReference `json:"secretRef"`
}

// +kubebuilder:object:root=true
// +kubebuilder:printcolumn:name="Host",type=string,JSONPath=".spec.host"

// Registry is a private container registry whose credential the pipelines of some projects use to look for new images.
type Registry struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the registry
	// +required
	Spec RegistrySpec `json:"spec"`
}

// +kubebuilder:object:root=true

// RegistryList contains a list of Registry
type RegistryList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Registry `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Registry{}, &RegistryList{})
		return nil
	})
}
