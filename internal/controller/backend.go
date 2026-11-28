/*
Copyright 2026 The Leash Authors.
*/

package controller

import (
	"errors"
	"fmt"
	"net"
	"sort"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
	"sigs.k8s.io/controller-runtime/pkg/client"

	leashv1alpha1 "github.com/simplyzee/leash/api/v1alpha1"
)

// Labels set on every generated network policy.
const (
	ManagedByLabel = "app.kubernetes.io/managed-by"
	ManagedByValue = "leash"
	PolicyLabel    = "leash.simplyzee.dev/agent-policy"
)

const (
	defaultDNSNamespace        = "kube-system"
	defaultClusterDomain       = "cluster.local"
	defaultFQDNPort      int32 = 443
	backendModeAuto            = "auto"
)

var defaultDNSLabels = map[string]string{"k8s-app": "kube-dns"}

// Backend turns an AgentPolicy into a network policy object for one enforcement engine.
type Backend interface {
	// Name is the backend name reported in status: cilium or kubernetes.
	Name() string
	// NewObject returns an empty object of the kind this backend manages.
	NewObject() client.Object
	// Apply writes the desired policy for p into obj, an object from NewObject.
	// It returns human-readable warnings for rules the backend cannot enforce;
	// those rules must be failed closed (left blocked).
	Apply(p *leashv1alpha1.AgentPolicy, obj client.Object) ([]string, error)
}

// NewBackend returns the backend with the given name.
func NewBackend(name, clusterDomain string) (Backend, error) {
	switch name {
	case leashv1alpha1.BackendCilium:
		return &CiliumBackend{ClusterDomain: clusterDomain}, nil
	case leashv1alpha1.BackendKubernetes:
		return &KubernetesBackend{}, nil
	default:
		return nil, fmt.Errorf("unknown network backend %q: want cilium or kubernetes", name)
	}
}

// DetectBackend resolves the backend mode. "auto" picks cilium when the
// CiliumNetworkPolicy API is served by the cluster and kubernetes otherwise.
func DetectBackend(dc discovery.DiscoveryInterface, mode string) (string, error) {
	switch mode {
	case leashv1alpha1.BackendCilium, leashv1alpha1.BackendKubernetes:
		return mode, nil
	case backendModeAuto, "":
	default:
		return "", fmt.Errorf("unknown --network-backend %q: want auto, cilium or kubernetes", mode)
	}

	resources, err := dc.ServerResourcesForGroupVersion(CiliumNetworkPolicyGVK.GroupVersion().String())
	if err != nil {
		if apierrors.IsNotFound(err) {
			return leashv1alpha1.BackendKubernetes, nil
		}
		return "", fmt.Errorf("discovering %s: %w", CiliumNetworkPolicyGVK.GroupVersion(), err)
	}
	for _, r := range resources.APIResources {
		if r.Kind == CiliumNetworkPolicyGVK.Kind {
			return leashv1alpha1.BackendCilium, nil
		}
	}
	return leashv1alpha1.BackendKubernetes, nil
}

// PolicyObjectName is the name of the network policy generated for p.
func PolicyObjectName(p *leashv1alpha1.AgentPolicy) string {
	return "leash-" + p.Name
}

// ValidatePolicy catches specs the CRD schema cannot, and protects against
// clusters where the CRD validation was skipped or is out of date.
func ValidatePolicy(p *leashv1alpha1.AgentPolicy) error {
	var errs []error
	sel := p.Spec.AgentSelector
	if len(sel.MatchLabels) == 0 && len(sel.MatchExpressions) == 0 {
		errs = append(errs, errors.New("agentSelector must not be empty; an empty selector would leash every pod in the namespace"))
	} else if _, err := metav1.LabelSelectorAsSelector(&sel); err != nil {
		errs = append(errs, fmt.Errorf("agentSelector: %w", err))
	}

	e := p.Spec.Egress
	for i, f := range e.FQDNs {
		if (f.MatchName == "") == (f.MatchPattern == "") {
			errs = append(errs, fmt.Errorf("egress.fqdns[%d]: exactly one of matchName or matchPattern must be set", i))
		}
	}
	for i, ep := range e.Endpoints {
		if _, err := metav1.LabelSelectorAsSelector(&ep.Selector); err != nil {
			errs = append(errs, fmt.Errorf("egress.endpoints[%d].selector: %w", i, err))
		}
	}
	for i, c := range e.CIDRs {
		if _, _, err := net.ParseCIDR(c.CIDR); err != nil {
			errs = append(errs, fmt.Errorf("egress.cidrs[%d].cidr: %w", i, err))
		}
		for j, ex := range c.Except {
			if _, _, err := net.ParseCIDR(ex); err != nil {
				errs = append(errs, fmt.Errorf("egress.cidrs[%d].except[%d]: %w", i, j, err))
			}
		}
	}
	return errors.Join(errs...)
}

// dnsTarget returns the namespace and labels of the cluster DNS pods.
func dnsTarget(e leashv1alpha1.EgressSpec) (string, map[string]string) {
	ns, labels := defaultDNSNamespace, defaultDNSLabels
	if e.DNS != nil {
		if e.DNS.Namespace != "" {
			ns = e.DNS.Namespace
		}
		if len(e.DNS.MatchLabels) > 0 {
			labels = e.DNS.MatchLabels
		}
	}
	return ns, labels
}

// endpointNamespace defaults an endpoint rule's namespace to the policy's.
func endpointNamespace(p *leashv1alpha1.AgentPolicy, ep leashv1alpha1.EndpointRule) string {
	if ep.Namespace != "" {
		return ep.Namespace
	}
	return p.Namespace
}

// sortedPorts de-duplicates and sorts ports so generated policies are stable.
func sortedPorts(ports []int32) []int32 {
	seen := make(map[int32]bool, len(ports))
	out := make([]int32, 0, len(ports))
	for _, p := range ports {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
