/*
Copyright 2026 The Leash Authors.
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Phases reported in AgentPolicy status.
const (
	PhaseEnforced = "Enforced"
	PhaseFrozen   = "Frozen"
	PhaseError    = "Error"
)

// Network backends that can enforce an AgentPolicy.
const (
	BackendCilium     = "cilium"
	BackendKubernetes = "kubernetes"
)

// Condition types reported in AgentPolicy status.
const (
	// ConditionReady is True when the policy has been written to the network backend.
	ConditionReady = "Ready"
	// ConditionDegraded is True when some rules in the spec cannot be enforced by the
	// active backend (for example FQDN rules without Cilium). Unenforceable rules are
	// always failed closed: the traffic they would allow stays blocked.
	ConditionDegraded = "Degraded"
)

// AgentPolicySpec defines what a set of AI agent pods is allowed to do.
// +kubebuilder:validation:XValidation:rule="(has(self.agentSelector.matchLabels) && size(self.agentSelector.matchLabels) > 0) || (has(self.agentSelector.matchExpressions) && size(self.agentSelector.matchExpressions) > 0)",message="agentSelector must not be empty; an empty selector would leash every pod in the namespace"
type AgentPolicySpec struct {
	// AgentSelector selects the agent pods, in this namespace, that the policy applies to.
	// +required
	AgentSelector metav1.LabelSelector `json:"agentSelector"`

	// Egress is the allowlist of destinations the agents may reach.
	// Anything not listed is denied. With the Cilium backend this includes DNS
	// lookups of names that are not listed.
	// +optional
	Egress EgressSpec `json:"egress,omitempty"`

	// Frozen is the kill switch. When true, all egress from the selected agents is
	// denied, including DNS, regardless of the allowlist.
	// +optional
	Frozen bool `json:"frozen,omitempty"`
}

// EgressSpec is an allowlist of egress destinations.
type EgressSpec struct {
	// FQDNs the agents may connect to, such as a model provider API.
	// Requires the Cilium backend. On the Kubernetes NetworkPolicy backend these
	// rules cannot be expressed and are blocked; the policy reports Degraded.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=64
	FQDNs []FQDNRule `json:"fqdns,omitempty"`

	// Endpoints are in-cluster pods the agents may connect to, such as MCP servers.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=64
	Endpoints []EndpointRule `json:"endpoints,omitempty"`

	// CIDRs the agents may connect to. Works on every backend, so use these to pin
	// external destinations when Cilium is not available.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=64
	CIDRs []CIDRRule `json:"cidrs,omitempty"`

	// DNS identifies the cluster DNS pods. Defaults to pods labelled
	// k8s-app=kube-dns in kube-system (CoreDNS on most distributions, including EKS).
	// +optional
	DNS *DNSServer `json:"dns,omitempty"`
}

// FQDNRule allows egress to a DNS name. Exactly one of matchName or matchPattern must be set.
// +kubebuilder:validation:XValidation:rule="has(self.matchName) != has(self.matchPattern)",message="exactly one of matchName or matchPattern must be set"
type FQDNRule struct {
	// MatchName is an exact DNS name, for example api.anthropic.com.
	// +optional
	// +kubebuilder:validation:Pattern=`^[-a-zA-Z0-9_.]+$`
	MatchName string `json:"matchName,omitempty"`

	// MatchPattern is a DNS name with wildcards, for example *.githubusercontent.com.
	// In Cilium, * matches within a single DNS label.
	// +optional
	// +kubebuilder:validation:Pattern=`^[-a-zA-Z0-9_.*]+$`
	MatchPattern string `json:"matchPattern,omitempty"`

	// Ports allowed (TCP). Defaults to 443.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:items:Minimum=1
	// +kubebuilder:validation:items:Maximum=65535
	Ports []int32 `json:"ports,omitempty"`
}

// EndpointRule allows egress to pods in the cluster.
type EndpointRule struct {
	// Namespace of the target pods. Defaults to the policy's namespace.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// Selector selects the target pods within Namespace.
	// +required
	Selector metav1.LabelSelector `json:"selector"`

	// Ports allowed (TCP). Empty means all ports.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:items:Minimum=1
	// +kubebuilder:validation:items:Maximum=65535
	Ports []int32 `json:"ports,omitempty"`
}

// CIDRRule allows egress to an IP range.
type CIDRRule struct {
	// CIDR to allow, for example 160.79.104.0/23.
	// +required
	// +kubebuilder:validation:MinLength=1
	CIDR string `json:"cidr"`

	// Except lists sub-ranges of CIDR to keep blocked.
	// +optional
	// +listType=atomic
	Except []string `json:"except,omitempty"`

	// Ports allowed (TCP). Empty means all ports.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:items:Minimum=1
	// +kubebuilder:validation:items:Maximum=65535
	Ports []int32 `json:"ports,omitempty"`
}

// DNSServer identifies the cluster DNS pods.
type DNSServer struct {
	// Namespace the DNS pods run in. Defaults to kube-system.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// MatchLabels selects the DNS pods. Defaults to k8s-app=kube-dns.
	// +optional
	MatchLabels map[string]string `json:"matchLabels,omitempty"`
}

// AgentPolicyStatus defines the observed state of AgentPolicy.
type AgentPolicyStatus struct {
	// ObservedGeneration is the spec generation last reconciled.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Phase is Enforced, Frozen or Error.
	// +optional
	// +kubebuilder:validation:Enum=Enforced;Frozen;Error
	Phase string `json:"phase,omitempty"`

	// Backend is the network backend enforcing this policy: cilium or kubernetes.
	// +optional
	Backend string `json:"backend,omitempty"`

	// NetworkPolicy is the name of the generated CiliumNetworkPolicy or NetworkPolicy.
	// +optional
	NetworkPolicy string `json:"networkPolicy,omitempty"`

	// FrozenAt is when the kill switch was last engaged.
	// +optional
	FrozenAt *metav1.Time `json:"frozenAt,omitempty"`

	// Conditions: Ready and Degraded.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=agp,categories=leash
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Backend",type=string,JSONPath=`.status.backend`
// +kubebuilder:printcolumn:name="Frozen",type=boolean,JSONPath=`.spec.frozen`
// +kubebuilder:printcolumn:name="Degraded",type=string,JSONPath=`.status.conditions[?(@.type=="Degraded")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// AgentPolicy keeps a set of AI agent pods on a leash: an egress allowlist and a kill switch.
type AgentPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   AgentPolicySpec   `json:"spec"`
	Status AgentPolicyStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// AgentPolicyList contains a list of AgentPolicy.
type AgentPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentPolicy `json:"items"`
}

func init() {
	SchemeBuilder.Register(&AgentPolicy{}, &AgentPolicyList{})
}
