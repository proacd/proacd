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

// PipelineSpec defines the desired state of Pipeline
// +kubebuilder:validation:XValidation:rule="self.layout == 'File' || (has(self.files) && size(self.files) > 0)",message="files is required unless the layout is File"
type PipelineSpec struct {
	// project is the name of the Project this pipeline belongs to.
	// +kubebuilder:validation:MinLength=1
	// +required
	Project string `json:"project"`

	// repository is the Repository where promotions are written.
	// +kubebuilder:validation:MinLength=1
	// +required
	Repository string `json:"repository"`

	// branch is the branch of the repository that applications track and that promotions change.
	// +kubebuilder:default=main
	// +optional
	Branch string `json:"branch,omitempty"`

	// layout says how a stage keeps what is promoted. Directory: each stage has a folder, and the files listed in
	// files are copied from the folder of a stage to the folder of the next (kustomize, plain manifests).
	// File: each stage has one file, which is copied whole to the file of the next stage, for example
	// values-dev.yaml to values-prod.yaml (Helm).
	// +kubebuilder:validation:Enum=Directory;File
	// +kubebuilder:default=Directory
	// +optional
	Layout string `json:"layout,omitempty"`

	// files lists the files, relative to the path of each stage, that are copied from a stage to the next one when
	// the layout is Directory. Patterns follow path.Match, for example "image.yaml" or "values/*.yaml".
	// Anything else in a stage folder stays as it is, so each stage keeps its own settings. Not used with the File layout.
	// +optional
	Files []string `json:"files,omitempty"`

	// strategy defines how a promotion reaches Git. Commit pushes straight to the branch.
	// PullRequest pushes a promotion branch that has to be merged.
	// +kubebuilder:validation:Enum=PullRequest;Commit
	// +kubebuilder:default=Commit
	// +optional
	Strategy string `json:"strategy,omitempty"`

	// pullRequest says how the pull requests of the PullRequest strategy are opened.
	// +optional
	PullRequest *PullRequestSettings `json:"pullRequest,omitempty"`

	// paused freezes the pipeline: nothing is promoted into any stage while it is true. Applications keep
	// syncing; only promotions stop. Use it during an incident.
	// +optional
	Paused bool `json:"paused,omitempty"`

	// stages are the ordered environments, for example dev, stg and prod.
	// +kubebuilder:validation:MinItems=1
	// +listType=map
	// +listMapKey=name
	// +required
	Stages []Stage `json:"stages"`
}

// PullRequestSettings configures the opening of pull requests (GitHub) and merge requests (GitLab).
type PullRequestSettings struct {
	// secretRef names a Secret, in the namespace of the pipeline, whose key "token" is an access token of the Git
	// host (GitHub or GitLab) allowed to open pull requests in the repository. Without it, the credentials of the
	// Repository are used, which works when they are a token and fails when they are an SSH key.
	// +optional
	SecretRef *SecretReference `json:"secretRef,omitempty"`
}

// Stage is one step of a Pipeline.
type Stage struct {
	// name identifies the stage inside the pipeline.
	// +kubebuilder:validation:MinLength=1
	// +required
	Name string `json:"name"`

	// environment is the name of the Environment resource.
	// +kubebuilder:validation:MinLength=1
	// +required
	Environment string `json:"environment"`

	// path says where this stage keeps what is promoted: its folder with the Directory layout, its file with
	// the File layout. It is relative to the root of the repository.
	// +kubebuilder:validation:MinLength=1
	// +required
	Path string `json:"path"`

	// approval configures manual approval before promoting into this stage.
	// +optional
	Approval *Approval `json:"approval,omitempty"`

	// promoteAfter makes the change wait before it is promoted into this stage: it must have been healthy in the
	// previous stage for this long. The wait starts when the previous stage runs exactly this change and is healthy,
	// and starts again if the change is replaced or the previous stage stops being healthy. When it ends the
	// promotion goes on as usual, so an approval, when required, is still asked for. A person with the promote
	// permission can skip the wait. For example 72h.
	// +optional
	PromoteAfter *metav1.Duration `json:"promoteAfter,omitempty"`

	// requireHealthy blocks promotion to the next stage until the applications are healthy.
	// +kubebuilder:default=true
	// +optional
	RequireHealthy bool `json:"requireHealthy,omitempty"`
}

// Approval configures manual approval.
type Approval struct {
	// required turns the approval gate on.
	// +optional
	Required bool `json:"required,omitempty"`

	// groups are the user groups allowed to approve.
	// +optional
	Groups []string `json:"groups,omitempty"`
}

// PipelineStatus defines the observed state of Pipeline.
type PipelineStatus struct {
	// stages reports the revision and phase of each stage.
	// +listType=map
	// +listMapKey=name
	// +optional
	Stages []StageStatus `json:"stages,omitempty"`

	// conditions represent the current state of the resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// StageStatus is the observed state of one stage.
type StageStatus struct {
	// name is the stage name.
	Name string `json:"name"`

	// revision is the revision currently deployed in this stage.
	// +optional
	Revision string `json:"revision,omitempty"`

	// phase is Idle, Scheduled, WaitingApproval, Promoting, Healthy or Failed.
	// +optional
	Phase string `json:"phase,omitempty"`

	// waitingSince is when the change pending for this stage began to wait for its promoteAfter time.
	// +optional
	WaitingSince *metav1.Time `json:"waitingSince,omitempty"`

	// promoteAt is when the pending change is promoted into this stage, when the stage has a promoteAfter time.
	// +optional
	PromoteAt *metav1.Time `json:"promoteAt,omitempty"`

	// message explains the phase in plain words.
	// +optional
	Message string `json:"message,omitempty"`

	// proposal identifies the pending change that needs approval. Approving it sets the
	// annotation approve.gitops.proacd.io/<stage>=<proposal>, which only the hub may do.
	// +optional
	Proposal string `json:"proposal,omitempty"`

	// branch is the promotion branch waiting to be merged, when the strategy is PullRequest.
	// +optional
	Branch string `json:"branch,omitempty"`

	// pullRequest is the address of the pull request or merge request that proposes the change.
	// +optional
	PullRequest string `json:"pullRequest,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// Pipeline is the Schema for the pipelines API
type Pipeline struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Pipeline
	// +required
	Spec PipelineSpec `json:"spec"`

	// status defines the observed state of Pipeline
	// +optional
	Status PipelineStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// PipelineList contains a list of Pipeline
type PipelineList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Pipeline `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Pipeline{}, &PipelineList{})
		return nil
	})
}
