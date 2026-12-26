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

// ProjectSpec defines the desired state of Project
type ProjectSpec struct {
	// description is free text.
	// +optional
	Description string `json:"description,omitempty"`

	// sourceRepositories lists the Repository names applications of this project may use.
	// An asterisk allows all.
	// +optional
	SourceRepositories []string `json:"sourceRepositories,omitempty"`

	// allowedImages lists the image repositories the pipelines of the project may watch, for example
	// ghcr.io/acme/* or docker.io/library/nginx. A trailing * matches anything after it. None is allowed when empty.
	// +optional
	AllowedImages []string `json:"allowedImages,omitempty"`

	// destinations lists the clusters and namespaces applications may deploy to.
	// +optional
	Destinations []ProjectDestination `json:"destinations,omitempty"`

	// clusterResources lists the cluster scoped kinds (for example ClusterRole) that
	// applications of this project may create. An asterisk allows all kinds.
	// By default no cluster scoped kind is allowed, except Namespace objects that
	// match one of the destinations.
	// +optional
	ClusterResources []string `json:"clusterResources,omitempty"`

	// display sets how the project looks in the UI: an icon and a color.
	// +optional
	Display *ProjectDisplay `json:"display,omitempty"`

	// roles map user groups to permissions inside the project.
	// +listType=map
	// +listMapKey=name
	// +optional
	Roles []ProjectRole `json:"roles,omitempty"`

	// notifications are the events of this project sent to notification channels that allow it.
	// +listType=map
	// +listMapKey=channel
	// +optional
	Notifications []ProjectNotification `json:"notifications,omitempty"`
}

// ProjectNotification is the events of a project that one channel receives.
type ProjectNotification struct {
	// channel names a NotificationChannel.
	// +required
	Channel string `json:"channel"`

	// events sent to it.
	// +listType=set
	// +kubebuilder:validation:items:Enum=approval;failure;deployed
	// +optional
	Events []string `json:"events,omitempty"`
}

// ProjectDisplay is the look of a project in the UI. Nothing here is uploaded:
// the icon is a short text (an emoji) or the address of an image.
type ProjectDisplay struct {
	// icon is a short text shown as the icon, usually one emoji.
	// +kubebuilder:validation:MaxLength=16
	// +optional
	Icon string `json:"icon,omitempty"`

	// iconURL is the https address of an image shown as the icon. The browser of
	// each user loads it from there. It takes the place of icon when it loads.
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:Pattern=`^https://[^\s]+$`
	// +optional
	IconURL string `json:"iconURL,omitempty"`

	// color is the accent of the project, as #rrggbb.
	// +kubebuilder:validation:Pattern=`^#[0-9a-fA-F]{6}$`
	// +optional
	Color string `json:"color,omitempty"`
}

// ProjectDestination allows a cluster and namespace.
type ProjectDestination struct {
	// cluster is the Cluster name. An asterisk allows all.
	// +kubebuilder:validation:MinLength=1
	// +required
	Cluster string `json:"cluster"`

	// namespace is the namespace. An asterisk allows all.
	// +kubebuilder:default="*"
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// ProjectRole grants permissions to groups.
type ProjectRole struct {
	// name identifies the role inside the project.
	// +kubebuilder:validation:MinLength=1
	// +required
	Name string `json:"name"`

	// groups are the user groups that hold this role.
	// +optional
	Groups []string `json:"groups,omitempty"`

	// permissions are the actions the role allows. admin allows all of them and
	// any permission also allows viewing.
	// +kubebuilder:validation:items:Enum=view;sync;promote;approve;admin
	// +optional
	Permissions []string `json:"permissions,omitempty"`

	// environments restricts the role to the named Environments. Empty means all of them.
	// +optional
	Environments []string `json:"environments,omitempty"`
}

// ProjectStatus defines the observed state of Project.
type ProjectStatus struct {
	// namespace is the namespace that holds the applications, environments and pipelines of the project.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// conditions represent the current state of the resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// Project is the Schema for the projects API
type Project struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Project
	// +required
	Spec ProjectSpec `json:"spec"`

	// status defines the observed state of Project
	// +optional
	Status ProjectStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// ProjectList contains a list of Project
type ProjectList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Project `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Project{}, &ProjectList{})
		return nil
	})
}
