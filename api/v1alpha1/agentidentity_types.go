/*
Copyright 2026 The Leash Authors.
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AgentIdentitySpec binds agent pods to a ServiceAccount and short-lived Vault credentials.
//
// API preview: the AgentIdentity controller lands in milestone 2. Until then this
// resource is accepted and stored, but nothing acts on it.
type AgentIdentitySpec struct {
	// AgentSelector selects the agent pods, in this namespace, this identity applies to.
	// +required
	AgentSelector metav1.LabelSelector `json:"agentSelector"`

	// ServiceAccountName the agents must run as.
	// +required
	// +kubebuilder:validation:MinLength=1
	ServiceAccountName string `json:"serviceAccountName"`

	// Vault issues short-lived credentials per agent run.
	// +optional
	Vault *VaultSpec `json:"vault,omitempty"`
}

// VaultSpec configures Vault Kubernetes auth for an agent.
type VaultSpec struct {
	// AuthMount is the Kubernetes auth mount path. Defaults to kubernetes.
	// +optional
	// +kubebuilder:default=kubernetes
	AuthMount string `json:"authMount,omitempty"`

	// Role is the Vault role to log in with.
	// +required
	// +kubebuilder:validation:MinLength=1
	Role string `json:"role"`

	// TTL caps the lifetime of issued credentials, for example 15m.
	// +optional
	TTL *metav1.Duration `json:"ttl,omitempty"`

	// SecretPaths the agent may read.
	// +optional
	// +listType=atomic
	SecretPaths []string `json:"secretPaths,omitempty"`
}

// AgentIdentityStatus defines the observed state of AgentIdentity.
type AgentIdentityStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=aid,categories=leash
// +kubebuilder:printcolumn:name="ServiceAccount",type=string,JSONPath=`.spec.serviceAccountName`
// +kubebuilder:printcolumn:name="Vault Role",type=string,JSONPath=`.spec.vault.role`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// AgentIdentity gives agents a scoped identity and short-lived credentials (preview).
type AgentIdentity struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   AgentIdentitySpec   `json:"spec"`
	Status AgentIdentityStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// AgentIdentityList contains a list of AgentIdentity.
type AgentIdentityList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentIdentity `json:"items"`
}

func init() {
	SchemeBuilder.Register(&AgentIdentity{}, &AgentIdentityList{})
}
