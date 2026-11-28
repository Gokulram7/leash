/*
Copyright 2026 The Leash Authors.
*/

package gateway

import (
	"context"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	leashv1alpha1 "github.com/simplyzee/leash/api/v1alpha1"
)

func newKubeClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := leashv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objs...).
		WithStatusSubresource(&leashv1alpha1.AgentPolicy{}, &leashv1alpha1.AgentRun{}).
		WithIndex(&corev1.Pod{}, PodIPIndex, IndexPodIPs).
		Build()
}

func agentPod(name, ip string, labels map[string]string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "agents", Labels: labels},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, PodIP: ip, PodIPs: []corev1.PodIP{{IP: ip}}},
	}
}

func TestKubeResolver(t *testing.T) {
	ctx := context.Background()
	policy := testPolicy(nil) // selects app=claude-agent
	other := testPolicy(func(p *leashv1alpha1.AgentPolicy) {
		p.Name = "broad"
		p.Spec.AgentSelector = metav1.LabelSelector{MatchLabels: map[string]string{"tier": "agents"}}
	})
	c := newKubeClient(t,
		policy, other,
		agentPod("claude-0", "10.0.0.5", map[string]string{"app": "claude-agent"}),
		agentPod("both-0", "10.0.0.6", map[string]string{"app": "claude-agent", "tier": "agents"}),
		agentPod("stray-0", "10.0.0.7", map[string]string{"app": "something-else"}),
	)
	r := &KubeResolver{Client: c}

	got, err := r.Resolve(ctx, "10.0.0.5")
	if err != nil || got.Pod.Name != "claude-0" || got.Policy.Name != "claude" {
		t.Fatalf("Resolve = %+v, %v", got, err)
	}

	for ip, want := range map[string]string{
		"10.0.0.6": "selected by 2 AgentPolicies (broad, claude)",
		"10.0.0.7": "not selected by any AgentPolicy",
		"10.0.0.9": "no running pod has IP",
	} {
		_, err := r.Resolve(ctx, ip)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Resolve(%s) error = %v, want %q", ip, err, want)
		}
		if _, ok := err.(*CallerError); !ok {
			t.Fatalf("Resolve(%s) error type %T, want *CallerError", ip, err)
		}
	}
}

func TestIndexPodIPsSkipsHostNetwork(t *testing.T) {
	p := agentPod("node-agent", "192.168.1.10", nil)
	p.Spec.HostNetwork = true
	if ips := IndexPodIPs(p); len(ips) != 0 {
		t.Fatalf("host-network pod indexed: %v", ips)
	}
}

func TestStatusStorePatchesUsage(t *testing.T) {
	ctx := context.Background()
	policy := testPolicy(func(p *leashv1alpha1.AgentPolicy) {
		p.Status.Phase = leashv1alpha1.PhaseEnforced
		p.Status.Usage = &leashv1alpha1.TokenUsage{Day: "2026-11-27", TotalTokens: 999, Exhausted: true}
	})
	c := newKubeClient(t, policy)
	s := &StatusStore{Client: c}

	key := types.NamespacedName{Namespace: "agents", Name: "claude"}
	if err := s.Save(ctx, key, leashv1alpha1.TokenUsage{Day: "2026-11-28"}); err != nil {
		t.Fatal(err)
	}
	got := &leashv1alpha1.AgentPolicy{}
	if err := c.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if u := got.Status.Usage; u == nil || u.Day != "2026-11-28" || u.TotalTokens != 0 || u.Exhausted {
		t.Fatalf("usage = %+v: zero values must overwrite", got.Status.Usage)
	}
	if got.Status.Phase != leashv1alpha1.PhaseEnforced {
		t.Fatal("other status fields must be left alone")
	}

	// A deleted policy is not an error.
	if err := s.Save(ctx, types.NamespacedName{Namespace: "agents", Name: "gone"}, leashv1alpha1.TokenUsage{}); err != nil {
		t.Fatalf("Save on missing policy: %v", err)
	}
}

type recordingNotifier struct{ texts []string }

func (r *recordingNotifier) Notify(_ context.Context, text string) error {
	r.texts = append(r.texts, text)
	return nil
}

func TestKubeApprover(t *testing.T) {
	caller := &Caller{Pod: types.NamespacedName{Namespace: "agents", Name: "claude-0"}, Policy: testPolicy(nil)}

	decide := func(t *testing.T, c client.Client, decision, reason string) {
		t.Helper()
		go func() {
			for i := 0; i < 200; i++ {
				var list leashv1alpha1.ToolApprovalList
				if err := c.List(context.Background(), &list, client.InNamespace("agents")); err == nil && len(list.Items) == 1 {
					ta := list.Items[0]
					ta.Spec.Decision, ta.Spec.Reason = decision, reason
					_ = c.Update(context.Background(), &ta)
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}

	t.Run("approved", func(t *testing.T) {
		c := newKubeClient(t)
		n := &recordingNotifier{}
		a := &KubeApprover{Client: c, Notifier: n, PollInterval: 10 * time.Millisecond}
		decide(t, c, leashv1alpha1.DecisionApproved, "")

		ok, _, err := a.Approve(context.Background(), ApprovalRequest{
			Caller: caller, Server: "github", Tool: "merge_pull_request", Arguments: []byte(`{"pr":42}`), Timeout: 5 * time.Second,
		})
		if err != nil || !ok {
			t.Fatalf("Approve = %v, %v", ok, err)
		}
		var list leashv1alpha1.ToolApprovalList
		if err := c.List(context.Background(), &list); err != nil || len(list.Items) != 1 {
			t.Fatalf("ToolApprovals: %v %v", list.Items, err)
		}
		ta := list.Items[0]
		if !strings.HasPrefix(ta.Name, "merge-pull-request-") || ta.Spec.Pod != "claude-0" || ta.Spec.Policy != "claude" || ta.Spec.Arguments != `{"pr":42}` || ta.Spec.ExpiresAt == nil {
			t.Fatalf("ToolApproval = %+v", ta)
		}
		if len(n.texts) != 1 || !strings.Contains(n.texts[0], "kubectl -n agents patch tap "+ta.Name) {
			t.Fatalf("notification = %v", n.texts)
		}
	})

	t.Run("denied", func(t *testing.T) {
		c := newKubeClient(t)
		a := &KubeApprover{Client: c, PollInterval: 10 * time.Millisecond}
		decide(t, c, leashv1alpha1.DecisionDenied, "not on a Friday")

		ok, reason, err := a.Approve(context.Background(), ApprovalRequest{Caller: caller, Server: "github", Tool: "merge_pull_request", Timeout: 5 * time.Second})
		if err != nil || ok || !strings.Contains(reason, "not on a Friday") {
			t.Fatalf("Approve = %v, %q, %v", ok, reason, err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		c := newKubeClient(t)
		a := &KubeApprover{Client: c, PollInterval: 10 * time.Millisecond}

		ok, reason, err := a.Approve(context.Background(), ApprovalRequest{Caller: caller, Server: "github", Tool: "x", Timeout: 50 * time.Millisecond})
		if err != nil || ok || !strings.Contains(reason, "no decision") {
			t.Fatalf("Approve = %v, %q, %v", ok, reason, err)
		}
	})
}

func TestKubeRunStore(t *testing.T) {
	ctx := context.Background()
	stale := &leashv1alpha1.AgentRun{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-0", Namespace: "agents"},
		Spec:       leashv1alpha1.AgentRunSpec{Policy: "claude", Pod: "claude-0", PodUID: "old"},
		Status:     leashv1alpha1.AgentRunStatus{Phase: leashv1alpha1.RunCompleted, ModelCalls: 9},
	}
	c := newKubeClient(t, stale)
	store := &KubeRunStore{Client: c}
	key := types.NamespacedName{Namespace: "agents", Name: "claude-0"}

	// A run left by an earlier pod with the same name is replaced, not continued.
	prev, err := store.Load(ctx, key, "new")
	if err != nil || prev != nil {
		t.Fatalf("Load = %+v, %v", prev, err)
	}
	if err := c.Get(ctx, key, &leashv1alpha1.AgentRun{}); err == nil {
		t.Fatal("stale run should be deleted")
	}

	now := metav1.NewTime(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	run := &leashv1alpha1.AgentRun{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-0", Namespace: "agents"},
		Spec:       leashv1alpha1.AgentRunSpec{Policy: "claude", Pod: "claude-0", PodUID: "new"},
		Status: leashv1alpha1.AgentRunStatus{StartedAt: &now, LastActivity: &now, ModelCalls: 2,
			Tokens: leashv1alpha1.TokenCounts{Input: 10, Output: 5, Total: 15}},
	}
	if err := store.Save(ctx, run); err != nil {
		t.Fatal(err)
	}
	got := &leashv1alpha1.AgentRun{}
	if err := c.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Phase != leashv1alpha1.RunRunning || got.Status.ModelCalls != 2 || got.Status.Tokens.Total != 15 ||
		got.Labels["leash.simplyzee.dev/policy"] != "claude" || got.Spec.PodUID != "new" {
		t.Fatalf("saved run = %+v", got)
	}

	// Once the operator has completed it, the gateway must not set it back to Running.
	got.Status.Phase = leashv1alpha1.RunCompleted
	if err := c.Status().Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	run.Status.ModelCalls = 3
	if err := store.Save(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Phase != leashv1alpha1.RunCompleted || got.Status.ModelCalls != 3 {
		t.Fatalf("after second save: phase %s, modelCalls %d", got.Status.Phase, got.Status.ModelCalls)
	}

	prev, err = store.Load(ctx, key, "new")
	if err != nil || prev == nil || prev.ModelCalls != 3 {
		t.Fatalf("Load = %+v, %v", prev, err)
	}
}
