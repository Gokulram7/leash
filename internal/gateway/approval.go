/*
Copyright 2026 The Leash Authors.
*/

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	leashv1alpha1 "github.com/simplyzee/leash/api/v1alpha1"
)

const maxApprovalArguments = 4096

// Labels on ToolApprovals.
const (
	labelManagedBy = "app.kubernetes.io/managed-by"
	labelPolicy    = "leash.simplyzee.dev/agent-policy"
	labelServer    = "leash.simplyzee.dev/mcp-server"
)

// ApprovalRequest is one tool call waiting for a human.
type ApprovalRequest struct {
	Caller    *Caller
	Server    string
	Tool      string
	Arguments json.RawMessage
	Timeout   time.Duration
}

// Approver asks a human to approve a tool call and waits for the answer.
type Approver interface {
	// Approve returns whether the call may go ahead, and why not.
	Approve(ctx context.Context, req ApprovalRequest) (approved bool, reason string, err error)
}

// Notifier tells humans an approval is waiting.
type Notifier interface {
	Notify(ctx context.Context, text string) error
}

// KubeApprover records each request as a ToolApproval and waits for someone to set
// its decision. Agents must not be able to write ToolApprovals: their
// ServiceAccounts need no RBAC for the gateway to work, so don't grant any.
type KubeApprover struct {
	Client       client.Client
	Notifier     Notifier // optional
	PollInterval time.Duration
	OnNotifyErr  func(error)
}

var nonNameChars = regexp.MustCompile(`[^a-z0-9-]+`)

func approvalNamePrefix(tool string) string {
	s := strings.Trim(nonNameChars.ReplaceAllString(strings.ToLower(tool), "-"), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s == "" {
		s = "tool"
	}
	return s + "-"
}

func (a *KubeApprover) Approve(ctx context.Context, req ApprovalRequest) (bool, string, error) {
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultApprovalTimeout
	}
	poll := a.PollInterval
	if poll <= 0 {
		poll = 2 * time.Second
	}
	args := string(req.Arguments)
	if len(args) > maxApprovalArguments {
		args = args[:maxApprovalArguments] + "…(truncated)"
	}
	expires := metav1.NewTime(time.Now().Add(timeout))

	ta := &leashv1alpha1.ToolApproval{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: approvalNamePrefix(req.Tool),
			Namespace:    req.Caller.Pod.Namespace,
			Labels: map[string]string{
				labelManagedBy: "leash",
				labelPolicy:    req.Caller.Policy.Name,
				labelServer:    req.Server,
			},
		},
		Spec: leashv1alpha1.ToolApprovalSpec{
			Policy:    req.Caller.Policy.Name,
			Pod:       req.Caller.Pod.Name,
			Server:    req.Server,
			Tool:      req.Tool,
			Arguments: args,
			ExpiresAt: &expires,
		},
	}
	if err := a.Client.Create(ctx, ta); err != nil {
		return false, "", fmt.Errorf("creating ToolApproval: %w", err)
	}
	key := types.NamespacedName{Namespace: ta.Namespace, Name: ta.Name}

	if a.Notifier != nil {
		if err := a.Notifier.Notify(ctx, approvalMessage(ta)); err != nil && a.OnNotifyErr != nil {
			a.OnNotifyErr(err)
		}
	}

	waitCtx, cancel := context.WithDeadline(ctx, expires.Time)
	defer cancel()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		cur := &leashv1alpha1.ToolApproval{}
		if err := a.Client.Get(waitCtx, key, cur); err == nil {
			switch cur.Spec.Decision {
			case leashv1alpha1.DecisionApproved:
				return true, "", nil
			case leashv1alpha1.DecisionDenied:
				reason := fmt.Sprintf("tool call denied by a human (ToolApproval %s)", key.Name)
				if cur.Spec.Reason != "" {
					reason += ": " + cur.Spec.Reason
				}
				return false, reason, nil
			}
		} else if client.IgnoreNotFound(err) != nil && waitCtx.Err() == nil {
			return false, "", fmt.Errorf("reading ToolApproval %s: %w", key.Name, err)
		}

		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return false, "the agent stopped waiting", ctx.Err()
			}
			return false, fmt.Sprintf("no decision on ToolApproval %s within %s", key.Name, timeout), nil
		case <-ticker.C:
		}
	}
}

func approvalMessage(ta *leashv1alpha1.ToolApproval) string {
	args := ta.Spec.Arguments
	if len(args) > 500 {
		args = args[:500] + "…"
	}
	return fmt.Sprintf(
		"🔐 *Leash: tool call needs approval*\n"+
			"Agent `%s/%s` (policy `%s`) wants to call `%s` on MCP server `%s`.\n"+
			"Arguments: ```%s```\n"+
			"Approve: `kubectl -n %s patch tap %s --type merge -p '{\"spec\":{\"decision\":\"Approved\"}}'`\n"+
			"Deny: `kubectl -n %s patch tap %s --type merge -p '{\"spec\":{\"decision\":\"Denied\"}}'`\n"+
			"Expires %s.",
		ta.Namespace, ta.Spec.Pod, ta.Spec.Policy, ta.Spec.Tool, ta.Spec.Server,
		args,
		ta.Namespace, ta.Name,
		ta.Namespace, ta.Name,
		ta.Spec.ExpiresAt.UTC().Format(time.RFC3339))
}

// SlackNotifier posts to a Slack incoming webhook.
type SlackNotifier struct {
	WebhookURL string
	HTTP       *http.Client
}

func (s *SlackNotifier) Notify(ctx context.Context, text string) error {
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := s.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("posting to Slack: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("posting to Slack: HTTP %d", resp.StatusCode)
	}
	return nil
}
