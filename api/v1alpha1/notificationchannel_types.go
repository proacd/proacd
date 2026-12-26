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

// The kinds of notification channel.
const (
	ChannelSlack    = "slack"
	ChannelTelegram = "telegram"
	ChannelEmail    = "email"
)

// The events a project can ask to be told about.
const (
	// EventApproval is a version waiting for someone to approve it.
	EventApproval = "approval"
	// EventFailure is something that stopped working, and also when it works again.
	EventFailure = "failure"
	// EventDeployed is a new version running healthy.
	EventDeployed = "deployed"
)

// NotificationChannelSpec defines where notifications are sent and who may send them there.
type NotificationChannelSpec struct {
	// type is the service that delivers the messages; email is sent through Resend.
	// +kubebuilder:validation:Enum=slack;telegram;email
	// +required
	Type string `json:"type"`

	// language of the messages.
	// +kubebuilder:validation:Enum=en;pt-BR;es
	// +kubebuilder:default=en
	// +optional
	Language string `json:"language,omitempty"`

	// projects are the projects that may send their events to this channel.
	// +listType=set
	// +optional
	Projects []string `json:"projects,omitempty"`

	// clusterAlerts also sends to this channel when an agent disconnects or comes back.
	// +optional
	ClusterAlerts bool `json:"clusterAlerts,omitempty"`

	// chatID is the Telegram chat, group or channel that receives the messages.
	// +optional
	ChatID string `json:"chatID,omitempty"`

	// from is the sender of the email, on a domain verified in Resend.
	// +optional
	From string `json:"from,omitempty"`

	// to are the addresses that receive the email.
	// +listType=set
	// +kubebuilder:validation:MaxItems=50
	// +optional
	To []string `json:"to,omitempty"`

	// secretRef names the Secret whose key "token" holds the Slack webhook address, the Telegram bot token or the Resend API key.
	// +required
	SecretRef SecretReference `json:"secretRef"`
}

// NotificationChannelStatus is how the last message went.
type NotificationChannelStatus struct {
	// lastSentAt is when a message was last delivered.
	// +optional
	LastSentAt *metav1.Time `json:"lastSentAt,omitempty"`

	// lastError is why the last message was not delivered; empty when it was.
	// +optional
	LastError string `json:"lastError,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Type",type=string,JSONPath=".spec.type"
// +kubebuilder:printcolumn:name="Error",type=string,JSONPath=".status.lastError"

// NotificationChannel is a place where the hub tells people what happens in the projects that may use it.
type NotificationChannel struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the channel
	// +required
	Spec NotificationChannelSpec `json:"spec"`

	// status is how the last message went
	// +optional
	Status NotificationChannelStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// NotificationChannelList contains a list of NotificationChannel
type NotificationChannelList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []NotificationChannel `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &NotificationChannel{}, &NotificationChannelList{})
		return nil
	})
}
