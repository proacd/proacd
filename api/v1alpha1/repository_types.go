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

// RepositorySpec defines the desired state of Repository
type RepositorySpec struct {
	// url is the repository address.
	// +kubebuilder:validation:MinLength=1
	// +required
	URL string `json:"url"`

	// type is the repository kind.
	// +kubebuilder:validation:Enum=git;oci;helm
	// +kubebuilder:default=git
	// +optional
	Type string `json:"type,omitempty"`

	// secretRef names the Secret that holds the credentials.
	// +optional
	SecretRef *SecretReference `json:"secretRef,omitempty"`

	// provider tells which Git host serves the repository, so ProaCD can open pull requests
	// (GitHub) or merge requests (GitLab). When empty it is detected from the URL.
	// +kubebuilder:validation:Enum=github;gitlab
	// +optional
	Provider string `json:"provider,omitempty"`

	// apiURL is the base address of the host API, for self-hosted installations whose API is not
	// at the host of the URL. For GitLab it is the web address, for example https://gitlab.example.com.
	// +optional
	APIURL string `json:"apiURL,omitempty"`

	// insecureSkipTLSVerify disables TLS verification. Use only for tests.
	// +optional
	InsecureSkipTLSVerify bool `json:"insecureSkipTLSVerify,omitempty"`
}

// RepositoryStatus defines the observed state of Repository.
type RepositoryStatus struct {
	// lastCheck is the last time the connection was verified.
	// +optional
	LastCheck *metav1.Time `json:"lastCheck,omitempty"`

	// conditions represent the current state of the resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// Repository is the Schema for the repositories API
type Repository struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Repository
	// +required
	Spec RepositorySpec `json:"spec"`

	// status defines the observed state of Repository
	// +optional
	Status RepositoryStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// RepositoryList contains a list of Repository
type RepositoryList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Repository `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Repository{}, &RepositoryList{})
		return nil
	})
}
