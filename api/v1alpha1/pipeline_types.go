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

// PipelineSpec defines the desired state of Pipeline. A pipeline takes the version of an application managed by
// ProaCD from one environment to the next: each stage is the release.yaml of an environment in the configuration
// repository, copied whole.
type PipelineSpec struct {
	// project is the name of the Project this pipeline belongs to.
	// +kubebuilder:validation:MinLength=1
	// +required
	Project string `json:"project"`

	// repository is the configuration repository, where promotions are written.
	// +kubebuilder:validation:MinLength=1
	// +required
	Repository string `json:"repository"`

	// branch is the branch of the repository that applications track and that promotions change.
	// +kubebuilder:default=main
	// +optional
	Branch string `json:"branch,omitempty"`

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

	// images are container images watched in their registries. A new version is written to Git in the first stage,
	// and then goes through the pipeline like any other change.
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=20
	// +optional
	Images []ImageUpdate `json:"images,omitempty"`

	// imageCheckInterval is how often the registries are asked for new versions. It is 2m when empty, and at least 1m.
	// +optional
	ImageCheckInterval *metav1.Duration `json:"imageCheckInterval,omitempty"`

	// templates watches the templates of a managed application. A commit that changes their folder is written to
	// the first stage, and then goes through the pipeline like a new image.
	// +optional
	Templates *TemplatesWatch `json:"templates,omitempty"`

	// stages are the ordered environments, for example dev, stg and prod.
	// +kubebuilder:validation:MinItems=1
	// +listType=map
	// +listMapKey=name
	// +required
	Stages []Stage `json:"stages"`
}

// TemplatesWatch is the folder of templates of a managed application.
type TemplatesWatch struct {
	// repository is the Repository of the application.
	// +kubebuilder:validation:MinLength=1
	// +required
	Repository string `json:"repository"`

	// path is the folder of the templates inside it.
	// +kubebuilder:validation:MinLength=1
	// +required
	Path string `json:"path"`

	// branch is the branch watched.
	// +kubebuilder:default=HEAD
	// +optional
	Branch string `json:"branch,omitempty"`
}

// TemplatesStatus is what is known about the watched templates.
type TemplatesStatus struct {
	// revision is the last commit of the branch that changed the folder.
	// +optional
	Revision string `json:"revision,omitempty"`

	// hash identifies the content of the folder at that commit.
	// +optional
	Hash string `json:"hash,omitempty"`

	// checkedAt is the last time the repository was read.
	// +optional
	CheckedAt *metav1.Time `json:"checkedAt,omitempty"`

	// message says why the templates could not be read or written.
	// +optional
	Message string `json:"message,omitempty"`
}

// ImageUpdate is one image watched in its registry.
type ImageUpdate struct {
	// name identifies the image in the status and in the commits.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=40
	// +required
	Name string `json:"name"`

	// repository is the image without a tag, for example ghcr.io/acme/api or nginx.
	// +kubebuilder:validation:MinLength=1
	// +required
	Repository string `json:"repository"`

	// secretRef names a Secret of type kubernetes.io/dockerconfigjson, in the namespace of the pipeline, to read
	// a private registry. Without it the registry is read anonymously.
	// +optional
	SecretRef *SecretReference `json:"secretRef,omitempty"`

	// plainHTTP reads the registry without TLS. Only for a test registry: the credentials would travel in clear.
	// +optional
	PlainHTTP bool `json:"plainHTTP,omitempty"`

	// policy says which tags are accepted and which one is the newest.
	// +required
	Policy ImagePolicy `json:"policy"`

	// write says where the new version is written.
	// +required
	Write ImageWrite `json:"write"`
}

// ImagePolicy chooses a tag. Set exactly one of its fields.
// +kubebuilder:validation:XValidation:rule="has(self.semver) != has(self.pattern)",message="set either semver or pattern"
type ImagePolicy struct {
	// semver is a range of versions, for example ">=1.0.0 <2.0.0". The highest version in it wins.
	// +kubebuilder:validation:MinLength=1
	// +optional
	Semver string `json:"semver,omitempty"`

	// pattern is a regular expression with one group that captures a number, for example ^main-(\d+)$. The tag
	// with the highest number wins.
	// +kubebuilder:validation:MinLength=1
	// +optional
	Pattern string `json:"pattern,omitempty"`
}

// ImageWrite says which value of which file holds the version of an image.
type ImageWrite struct {
	// key is the path of the value inside the YAML, for example image.tag or
	// spec.template.spec.containers[name=api].image.
	// +kubebuilder:validation:MinLength=1
	// +required
	Key string `json:"key"`

	// value is what is written: Tag (1.5.0), Image (repository:1.5.0) or Digest (sha256:...).
	// +kubebuilder:validation:Enum=Tag;Image;Digest
	// +kubebuilder:default=Tag
	// +optional
	Value string `json:"value,omitempty"`
}

// ImageStatus is what is known about one watched image.
type ImageStatus struct {
	// name is the name of the image in the spec.
	Name string `json:"name"`

	// latest is the newest tag the policy accepts.
	// +optional
	Latest string `json:"latest,omitempty"`

	// written is the last tag that was written to Git, or found already there. It is not written again, so a
	// change reverted in Git stays reverted until a newer tag appears.
	// +optional
	Written string `json:"written,omitempty"`

	// checkedAt is the last time the registry was asked.
	// +optional
	CheckedAt *metav1.Time `json:"checkedAt,omitempty"`

	// message explains why nothing could be written.
	// +optional
	Message string `json:"message,omitempty"`
}

// PullRequestSettings configures the opening of pull requests (GitHub) and merge requests (GitLab).
type PullRequestSettings struct {
	// secretRef names a Secret, in the namespace of the pipeline, whose key "token" is an access token of the Git
	// host (GitHub or GitLab) allowed to open pull requests in the repository. Without it, the credentials of the
	// Repository are used, which works when they are a token and fails when they are an SSH key.
	// +optional
	SecretRef *SecretReference `json:"secretRef,omitempty"`
}

// StageTag creates a Git tag in the repository of the code when the change of a stage is approved.
type StageTag struct {
	// repository is the Repository, of the hub, where the tag is created: the one with the code of the image.
	// Its credential must be allowed to push tags.
	// +kubebuilder:validation:MinLength=1
	// +required
	Repository string `json:"repository"`

	// image, without a tag, names the tag: the Git tag gets the same name as the tag of this image that is being
	// promoted. Its label org.opencontainers.image.revision says which commit is tagged.
	// +kubebuilder:validation:MinLength=1
	// +required
	Image string `json:"image"`
}

// Stage is one step of a Pipeline.
// +kubebuilder:validation:XValidation:rule="!has(self.createTag) || (has(self.approval) && has(self.approval.required) && self.approval.required)",message="createTag needs the stage to require approval"
type Stage struct {
	// name identifies the stage inside the pipeline.
	// +kubebuilder:validation:MinLength=1
	// +required
	Name string `json:"name"`

	// environment is the name of the Environment resource.
	// +kubebuilder:validation:MinLength=1
	// +required
	Environment string `json:"environment"`

	// path is the release.yaml of the application in this environment, relative to the root of the configuration
	// repository: projects/<project>/apps/<application>/<environment>/release.yaml.
	// +kubebuilder:validation:MinLength=1
	// +required
	Path string `json:"path"`

	// approval configures manual approval before promoting into this stage.
	// +optional
	Approval *Approval `json:"approval,omitempty"`

	// createTag creates a Git tag when the change into this stage is approved. The stage must require approval, and
	// cannot be the first, which nothing is promoted into.
	// +optional
	CreateTag *StageTag `json:"createTag,omitempty"`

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

	// templates is what is known about the watched folder of templates.
	// +optional
	Templates *TemplatesStatus `json:"templates,omitempty"`

	// images is what is known about each watched image.
	// +listType=map
	// +listMapKey=name
	// +optional
	Images []ImageStatus `json:"images,omitempty"`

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
