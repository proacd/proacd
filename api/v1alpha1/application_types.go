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

// ApplicationSpec defines the desired state of Application
// +kubebuilder:validation:XValidation:rule="has(self.environment) || (has(self.destination) && has(self.destination.cluster) && size(self.destination.cluster) > 0)",message="destination.cluster is required unless environment is set"
type ApplicationSpec struct {
	// project is the name of the Project this application belongs to.
	// +kubebuilder:validation:MinLength=1
	// +required
	Project string `json:"project"`

	// source describes where the manifests come from.
	// +required
	Source ApplicationSource `json:"source"`

	// environment names the Environment of the project the application is deployed to. The cluster
	// and the namespace are then the ones of the environment: the controller keeps destination in
	// line with it, so it can be left out. Without an environment, destination says where to deploy.
	// +optional
	Environment string `json:"environment,omitempty"`

	// destination describes where the manifests are deployed. It is required unless environment is set.
	// +optional
	Destination ApplicationDestination `json:"destination,omitempty"`

	// deletionPolicy says what happens to the resources of the application when it is deleted:
	// Orphan leaves them in the cluster, Delete removes the ones it deployed. A namespace made by
	// syncPolicy.createNamespace is never removed. With Delete, the application is only removed
	// once its cluster could be reached; if that cluster is gone for good, remove the finalizer
	// gitops.proacd.io/resources by hand.
	// +kubebuilder:validation:Enum=Orphan;Delete
	// +kubebuilder:default=Orphan
	// +optional
	DeletionPolicy string `json:"deletionPolicy,omitempty"`

	// paused stops automatic sync, of new revisions and of self-heal, without changing the sync policy. The
	// application is still compared with Git, and a person may still sync it or roll it back.
	// +optional
	Paused bool `json:"paused,omitempty"`

	// syncPolicy controls how and when the application is synced.
	// +optional
	SyncPolicy *SyncPolicy `json:"syncPolicy,omitempty"`
}

// ApplicationSource points to a path inside a Repository, or to software the hub carries.
// +kubebuilder:validation:XValidation:rule="has(self.repository) != has(self.builtin)",message="set either repository or builtin"
type ApplicationSource struct {
	// repository is the name of the Repository resource. It is empty for a built-in source.
	// +optional
	Repository string `json:"repository,omitempty"`

	// builtin names software the hub carries and installs by itself, such as the External Secrets Operator.
	// It takes the place of repository, path and targetRevision, and only the hub sets it.
	// +kubebuilder:validation:Enum=external-secrets
	// +optional
	Builtin string `json:"builtin,omitempty"`

	// path is the directory inside the repository.
	// +kubebuilder:default="."
	// +optional
	Path string `json:"path,omitempty"`

	// targetRevision is a branch, tag or commit SHA.
	// +kubebuilder:default="HEAD"
	// +optional
	TargetRevision string `json:"targetRevision,omitempty"`

	// type forces the renderer. When empty it is detected from the path contents.
	// +kubebuilder:validation:Enum=Directory;Helm;Kustomize
	// +optional
	Type string `json:"type,omitempty"`

	// helm holds Helm specific options.
	// +optional
	Helm *HelmSource `json:"helm,omitempty"`

	// values makes this an application managed by ProaCD: path holds only templates, in the syntax of Helm,
	// and the values and the version to run come from the configuration repository.
	// +optional
	Values *ValuesSource `json:"values,omitempty"`
}

// Uses says whether the source reads the Repository of that name, for the manifests or for the values.
func (s ApplicationSource) Uses(repository string) bool {
	return s.Repository == repository || (s.Values != nil && s.Values.Repository == repository)
}

// ValuesSource is where the values of a managed application are kept. Among them, templates.revision says
// which commit of the source the application runs.
type ValuesSource struct {
	// repository is the name of the Repository resource, the configuration repository.
	// +kubebuilder:validation:MinLength=1
	// +required
	Repository string `json:"repository"`

	// path is the folder of the application in that repository.
	// +kubebuilder:validation:MinLength=1
	// +required
	Path string `json:"path"`

	// targetRevision is the branch of that repository to follow.
	// +kubebuilder:default="HEAD"
	// +optional
	TargetRevision string `json:"targetRevision,omitempty"`

	// files are the value files, relative to path, merged in order.
	// +kubebuilder:validation:MinItems=1
	// +listType=atomic
	// +required
	Files []string `json:"files"`
}

// HelmSource holds Helm specific options.
type HelmSource struct {
	// releaseName overrides the Helm release name.
	// +optional
	ReleaseName string `json:"releaseName,omitempty"`

	// valueFiles are value files relative to the source path.
	// +optional
	ValueFiles []string `json:"valueFiles,omitempty"`
}

// ApplicationDestination selects a cluster and namespace.
type ApplicationDestination struct {
	// cluster is the name of the Cluster resource.
	// +optional
	Cluster string `json:"cluster,omitempty"`

	// namespace is the default target namespace.
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// SyncPolicy controls automated syncing.
type SyncPolicy struct {
	// automated enables syncing without manual action.
	// +optional
	Automated *AutomatedSync `json:"automated,omitempty"`

	// createNamespace creates the destination namespace when it does not exist. The namespace is not
	// part of the application: it is left in place when the application is pruned or removed.
	// +optional
	CreateNamespace bool `json:"createNamespace,omitempty"`
}

// AutomatedSync configures automated sync behaviour.
type AutomatedSync struct {
	// prune deletes resources that are no longer in Git.
	// +optional
	Prune bool `json:"prune,omitempty"`

	// selfHeal reverts manual changes in the cluster.
	// +optional
	SelfHeal bool `json:"selfHeal,omitempty"`
}

// ResourceRef identifies a Kubernetes object managed by an Application.
type ResourceRef struct {
	// group is the API group. Empty for the core group.
	// +optional
	Group string `json:"group,omitempty"`

	// version is the API version.
	// +required
	Version string `json:"version"`

	// kind is the object kind.
	// +required
	Kind string `json:"kind"`

	// namespace is empty for cluster scoped objects.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// name is the object name.
	// +required
	Name string `json:"name"`
}

// SyncRecord is one sync of an application.
type SyncRecord struct {
	// id numbers the syncs of the application, from 1; a rollback names one by it.
	// +required
	ID int64 `json:"id"`

	// revision is what was synced: the commit of the source.
	// +required
	Revision string `json:"revision"`

	// syncedAt is when the sync finished.
	// +required
	SyncedAt metav1.Time `json:"syncedAt"`

	// trigger is how the sync began: Automated by the policy, Manual by a person, or Rollback.
	// +kubebuilder:validation:Enum=Automated;Manual;Rollback
	// +required
	Trigger string `json:"trigger"`

	// by is who asked for a manual sync or a rollback.
	// +optional
	By string `json:"by,omitempty"`
}

// ApplicationStatus defines the observed state of Application.
type ApplicationStatus struct {
	// syncStatus is Synced, OutOfSync or Unknown.
	// +kubebuilder:validation:Enum=Synced;OutOfSync;Unknown
	// +optional
	SyncStatus string `json:"syncStatus,omitempty"`

	// healthStatus is Healthy, Progressing, Degraded, Missing or Unknown.
	// +optional
	HealthStatus string `json:"healthStatus,omitempty"`

	// revision is the last revision that was synced.
	// +optional
	Revision string `json:"revision,omitempty"`

	// sourceRevision is the revision currently at the tip of the source in Git.
	// +optional
	SourceRevision string `json:"sourceRevision,omitempty"`

	// templatesRevision is, for a managed application, the commit of the templates that were compared.
	// +optional
	TemplatesRevision string `json:"templatesRevision,omitempty"`

	// images are the images of the containers that are running in the cluster.
	// +listType=atomic
	// +optional
	Images []string `json:"images,omitempty"`

	// lastSyncedAt is the last time a sync finished successfully.
	// +optional
	LastSyncedAt *metav1.Time `json:"lastSyncedAt,omitempty"`

	// outOfSyncReason explains in plain words why the application is OutOfSync.
	// +optional
	OutOfSyncReason string `json:"outOfSyncReason,omitempty"`

	// history is the last syncs, newest last, which a rollback can go back to.
	// +kubebuilder:validation:MaxItems=10
	// +listType=atomic
	// +optional
	History []SyncRecord `json:"history,omitempty"`

	// resources is the inventory of objects applied by the last sync. It is used for pruning.
	// +optional
	Resources []ResourceRef `json:"resources,omitempty"`

	// conditions represent the current state of the resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:printcolumn:name="Sync",type=string,JSONPath=`.status.syncStatus`
// +kubebuilder:printcolumn:name="Health",type=string,JSONPath=`.status.healthStatus`
// +kubebuilder:printcolumn:name="Revision",type=string,JSONPath=`.status.revision`
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// Application is the Schema for the applications API
type Application struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Application
	// +required
	Spec ApplicationSpec `json:"spec"`

	// status defines the observed state of Application
	// +optional
	Status ApplicationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// ApplicationList contains a list of Application
type ApplicationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Application `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Application{}, &ApplicationList{})
		return nil
	})
}
