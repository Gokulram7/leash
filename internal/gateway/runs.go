/*
Copyright 2026 The Leash Authors.
*/

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	leashv1alpha1 "github.com/simplyzee/leash/api/v1alpha1"
	"github.com/simplyzee/leash/internal/audit"
)

const (
	maxRunModels = 20
	maxRunTools  = 50
	// idleRunTTL is how long a run that has been written and gone quiet stays in memory.
	idleRunTTL = time.Hour
)

// RunStore persists AgentRuns.
type RunStore interface {
	// Load returns the stored status of the run for pod, or nil if there is none
	// for this pod UID.
	Load(ctx context.Context, pod types.NamespacedName, uid types.UID) (*leashv1alpha1.AgentRunStatus, error)
	// Save creates the run if needed and writes its status.
	Save(ctx context.Context, run *leashv1alpha1.AgentRun) error
}

// RunRecorder is an audit sink that keeps one AgentRun per agent pod up to date.
// Counts are kept in memory and flushed periodically, like token budgets.
type RunRecorder struct {
	store RunStore
	now   func() time.Time

	mu   sync.Mutex
	runs map[types.UID]*runState
}

type runState struct {
	pod    types.NamespacedName
	uid    types.UID
	policy string
	status leashv1alpha1.AgentRunStatus
	models map[string]*leashv1alpha1.ModelUsage
	tools  map[string]*leashv1alpha1.ToolUsage
	loaded bool
	dirty  bool
}

// NewRunRecorder returns a RunRecorder that persists to store.
func NewRunRecorder(store RunStore) *RunRecorder {
	return &RunRecorder{store: store, now: time.Now, runs: map[types.UID]*runState{}}
}

// Record counts a gateway decision against the caller's run.
func (r *RunRecorder) Record(e audit.Event) {
	if e.Pod == "" || e.PodUID == "" || e.Source == "operator" {
		return
	}
	ts := e.Time
	if ts.IsZero() {
		ts = r.now()
	}
	t := metav1.NewTime(ts.UTC().Truncate(time.Second))

	r.mu.Lock()
	defer r.mu.Unlock()
	uid := types.UID(e.PodUID)
	s := r.runs[uid]
	if s == nil {
		s = &runState{
			pod:    types.NamespacedName{Namespace: e.Namespace, Name: e.Pod},
			uid:    uid,
			models: map[string]*leashv1alpha1.ModelUsage{},
			tools:  map[string]*leashv1alpha1.ToolUsage{},
		}
		r.runs[uid] = s
	}
	s.policy = e.Policy
	s.dirty = true
	st := &s.status
	if st.StartedAt == nil {
		st.StartedAt = &t
	}
	st.LastActivity = &t

	refused := e.Decision == audit.Denied || e.Decision == audit.BudgetExhausted ||
		e.Decision == audit.ApprovalDenied || e.Decision == audit.ApprovalError
	if refused {
		st.Denied++
		target := e.Model
		kind := "model"
		if e.Action == audit.ActionMCPCall || e.Action == audit.ActionMCPAccess {
			kind, target = "mcp", e.Server
			if e.Tool != "" {
				target += "/" + e.Tool
			}
		}
		st.LastDenial = &leashv1alpha1.Denial{Time: t, Kind: kind, Target: target, Reason: e.Reason}
	}

	switch e.Action {
	case audit.ActionModelCall:
		if e.Decision == audit.Allowed {
			st.ModelCalls++
			if e.Model != "" {
				s.model(e.Model).Calls++
			}
		}
	case audit.ActionModelUsage:
		st.Tokens.Input += e.InputTokens
		st.Tokens.Output += e.OutputTokens
		st.Tokens.Total += e.InputTokens + e.OutputTokens
		if e.Model != "" {
			m := s.model(e.Model)
			m.InputTokens += e.InputTokens
			m.OutputTokens += e.OutputTokens
		}
	case audit.ActionMCPCall:
		tool := s.tool(e.Server, e.Tool)
		switch e.Decision {
		case audit.Allowed:
			st.ToolCalls++
			tool.Calls++
		case audit.ApprovalRequested:
			st.Approvals.Requested++
		case audit.Approved:
			st.Approvals.Approved++
		case audit.ApprovalDenied:
			st.Approvals.Denied++
			tool.Denied++
		default:
			if refused {
				tool.Denied++
			}
		}
	}
}

func (s *runState) model(name string) *leashv1alpha1.ModelUsage {
	m := s.models[name]
	if m == nil {
		m = &leashv1alpha1.ModelUsage{Name: name}
		s.models[name] = m
	}
	return m
}

func (s *runState) tool(server, name string) *leashv1alpha1.ToolUsage {
	k := server + "/" + name
	t := s.tools[k]
	if t == nil {
		t = &leashv1alpha1.ToolUsage{Server: server, Name: name}
		s.tools[k] = t
	}
	return t
}

// merge folds a stored status (from before a gateway restart) into s.
func (s *runState) merge(prev *leashv1alpha1.AgentRunStatus) {
	st := &s.status
	if prev.StartedAt != nil && (st.StartedAt == nil || prev.StartedAt.Before(st.StartedAt)) {
		st.StartedAt = prev.StartedAt
	}
	if st.LastActivity == nil {
		st.LastActivity = prev.LastActivity
	}
	if st.LastDenial == nil {
		st.LastDenial = prev.LastDenial
	}
	st.Tokens.Input += prev.Tokens.Input
	st.Tokens.Output += prev.Tokens.Output
	st.Tokens.Total += prev.Tokens.Total
	st.ModelCalls += prev.ModelCalls
	st.ToolCalls += prev.ToolCalls
	st.Denied += prev.Denied
	st.Approvals.Requested += prev.Approvals.Requested
	st.Approvals.Approved += prev.Approvals.Approved
	st.Approvals.Denied += prev.Approvals.Denied
	for _, m := range prev.Models {
		cur := s.model(m.Name)
		cur.Calls += m.Calls
		cur.InputTokens += m.InputTokens
		cur.OutputTokens += m.OutputTokens
	}
	for _, t := range prev.Tools {
		cur := s.tool(t.Server, t.Name)
		cur.Calls += t.Calls
		cur.Denied += t.Denied
	}
}

// snapshot builds the AgentRun to save. Callers hold r.mu.
func (s *runState) snapshot() *leashv1alpha1.AgentRun {
	run := &leashv1alpha1.AgentRun{
		ObjectMeta: metav1.ObjectMeta{Namespace: s.pod.Namespace, Name: s.pod.Name},
		Spec:       leashv1alpha1.AgentRunSpec{Policy: s.policy, Pod: s.pod.Name, PodUID: string(s.uid)},
		Status:     *s.status.DeepCopy(),
	}
	run.Status.Models = nil
	for _, m := range s.models {
		run.Status.Models = append(run.Status.Models, *m)
	}
	sort.Slice(run.Status.Models, func(i, j int) bool {
		a, b := run.Status.Models[i], run.Status.Models[j]
		if ta, tb := a.InputTokens+a.OutputTokens, b.InputTokens+b.OutputTokens; ta != tb {
			return ta > tb
		}
		return a.Name < b.Name
	})
	if len(run.Status.Models) > maxRunModels {
		run.Status.Models = run.Status.Models[:maxRunModels]
	}
	run.Status.Tools = nil
	for _, t := range s.tools {
		run.Status.Tools = append(run.Status.Tools, *t)
	}
	sort.Slice(run.Status.Tools, func(i, j int) bool {
		a, b := run.Status.Tools[i], run.Status.Tools[j]
		if ca, cb := a.Calls+a.Denied, b.Calls+b.Denied; ca != cb {
			return ca > cb
		}
		return a.Server+"/"+a.Name < b.Server+"/"+b.Name
	})
	if len(run.Status.Tools) > maxRunTools {
		run.Status.Tools = run.Status.Tools[:maxRunTools]
	}
	return run
}

// Flush writes every changed run.
func (r *RunRecorder) Flush(ctx context.Context) error {
	r.mu.Lock()
	var pending []*runState
	now := r.now()
	for uid, s := range r.runs {
		switch {
		case s.dirty:
			pending = append(pending, s)
		case s.status.LastActivity != nil && now.Sub(s.status.LastActivity.Time) > idleRunTTL:
			delete(r.runs, uid)
		}
	}
	r.mu.Unlock()

	var errs []error
	for _, s := range pending {
		r.mu.Lock()
		loaded, pod, uid := s.loaded, s.pod, s.uid
		r.mu.Unlock()
		if !loaded {
			prev, err := r.store.Load(ctx, pod, uid)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			r.mu.Lock()
			if prev != nil {
				s.merge(prev)
			}
			s.loaded = true
			r.mu.Unlock()
		}

		r.mu.Lock()
		run := s.snapshot()
		s.dirty = false
		r.mu.Unlock()
		if err := r.store.Save(ctx, run); err != nil {
			errs = append(errs, err)
			r.mu.Lock()
			s.dirty = true
			r.mu.Unlock()
		}
	}
	return errors.Join(errs...)
}

// Run flushes every interval until ctx ends, then once more.
func (r *RunRecorder) Run(ctx context.Context, interval time.Duration, onError func(error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := r.Flush(flushCtx); err != nil && onError != nil {
				onError(err)
			}
			return
		case <-t.C:
			if err := r.Flush(ctx); err != nil && onError != nil {
				onError(err)
			}
		}
	}
}

// KubeRunStore stores runs as AgentRun objects. It needs a client that reads
// AgentRuns directly (not from a cache the gateway would otherwise not need).
type KubeRunStore struct {
	Client client.Client
}

func (k *KubeRunStore) Load(ctx context.Context, pod types.NamespacedName, uid types.UID) (*leashv1alpha1.AgentRunStatus, error) {
	run := &leashv1alpha1.AgentRun{}
	if err := k.Client.Get(ctx, pod, run); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if run.Spec.PodUID != string(uid) {
		// An earlier pod with the same name. Its record is replaced.
		if err := k.Client.Delete(ctx, run, client.Preconditions{UID: &run.UID}); client.IgnoreNotFound(err) != nil {
			return nil, err
		}
		return nil, nil
	}
	return run.Status.DeepCopy(), nil
}

func (k *KubeRunStore) Save(ctx context.Context, run *leashv1alpha1.AgentRun) error {
	create := &leashv1alpha1.AgentRun{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: run.Namespace,
			Name:      run.Name,
			Labels: map[string]string{
				"leash.simplyzee.dev/policy": run.Spec.Policy,
			},
		},
		Spec: run.Spec,
	}
	if err := k.Client.Create(ctx, create); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}

	// The gateway owns the counters; the operator owns phase and endedAt, so they
	// are left out of the patch, except to mark a new run Running.
	st := run.Status
	status := map[string]interface{}{
		"startedAt":    st.StartedAt,
		"lastActivity": st.LastActivity,
		"tokens":       map[string]int64{"input": st.Tokens.Input, "output": st.Tokens.Output, "total": st.Tokens.Total},
		"modelCalls":   st.ModelCalls,
		"toolCalls":    st.ToolCalls,
		"denied":       st.Denied,
		"approvals": map[string]int64{
			"requested": st.Approvals.Requested, "approved": st.Approvals.Approved, "denied": st.Approvals.Denied,
		},
		"models":     st.Models,
		"tools":      st.Tools,
		"lastDenial": st.LastDenial,
	}
	current := &leashv1alpha1.AgentRun{}
	if err := k.Client.Get(ctx, client.ObjectKeyFromObject(run), current); err == nil && current.Status.Phase == "" {
		status["phase"] = leashv1alpha1.RunRunning
	}
	patch, err := json.Marshal(map[string]interface{}{"status": status})
	if err != nil {
		return err
	}
	obj := &leashv1alpha1.AgentRun{ObjectMeta: metav1.ObjectMeta{Namespace: run.Namespace, Name: run.Name}}
	return client.IgnoreNotFound(k.Client.Status().Patch(ctx, obj, client.RawPatch(types.MergePatchType, patch)))
}
