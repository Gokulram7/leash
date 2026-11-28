/*
Copyright 2026 The Leash Authors.
*/

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	leashv1alpha1 "github.com/simplyzee/leash/api/v1alpha1"
)

// UsageStore persists a policy's daily usage.
type UsageStore interface {
	Save(ctx context.Context, policy types.NamespacedName, usage leashv1alpha1.TokenUsage) error
}

// Budget tracks token usage per AgentPolicy per UTC day. Counts live in memory
// and are flushed to AgentPolicy status, which is also where they are reloaded
// from after a restart. Run a single gateway replica so counts aren't split.
type Budget struct {
	store UsageStore
	now   func() time.Time

	mu      sync.Mutex
	entries map[types.NamespacedName]*budgetEntry
}

type budgetEntry struct {
	usage leashv1alpha1.TokenUsage
	limit *int64
	dirty bool
}

// NewBudget returns a Budget that persists to store.
func NewBudget(store UsageStore) *Budget {
	return &Budget{store: store, now: time.Now, entries: map[types.NamespacedName]*budgetEntry{}}
}

func utcDay(t time.Time) string { return t.UTC().Format("2006-01-02") }

// entry returns today's entry for p, seeding it from status after a restart and
// resetting it at midnight UTC. Callers hold b.mu.
func (b *Budget) entry(p *leashv1alpha1.AgentPolicy) *budgetEntry {
	key := types.NamespacedName{Namespace: p.Namespace, Name: p.Name}
	today := utcDay(b.now())
	e := b.entries[key]
	switch {
	case e == nil:
		e = &budgetEntry{usage: leashv1alpha1.TokenUsage{Day: today}}
		if s := p.Status.Usage; s != nil && s.Day == today {
			e.usage = *s
		} else if s != nil {
			e.dirty = true // clear yesterday's numbers from status
		}
		b.entries[key] = e
	case e.usage.Day != today:
		e.usage = leashv1alpha1.TokenUsage{Day: today}
		e.dirty = true
	}
	if p.Spec.Models != nil {
		e.limit = p.Spec.Models.DailyTokenBudget
	} else {
		e.limit = nil
	}
	e.usage.Exhausted = e.limit != nil && e.usage.TotalTokens >= *e.limit
	return e
}

// Check reports whether p has budget left, with today's total and the limit (0 if none).
func (b *Budget) Check(p *leashv1alpha1.AgentPolicy) (ok bool, used, limit int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entry(p)
	if e.limit == nil {
		return true, e.usage.TotalTokens, 0
	}
	return !e.usage.Exhausted, e.usage.TotalTokens, *e.limit
}

// Add records tokens used by one call.
func (b *Budget) Add(p *leashv1alpha1.AgentPolicy, input, output int64) {
	if input == 0 && output == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entry(p)
	e.usage.InputTokens += input
	e.usage.OutputTokens += output
	e.usage.TotalTokens = e.usage.InputTokens + e.usage.OutputTokens
	e.usage.Exhausted = e.limit != nil && e.usage.TotalTokens >= *e.limit
	e.dirty = true
}

// Usage returns the in-memory usage for a policy.
func (b *Budget) Usage(key types.NamespacedName) (leashv1alpha1.TokenUsage, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.entries[key]
	if !ok {
		return leashv1alpha1.TokenUsage{}, false
	}
	return e.usage, true
}

// Flush saves changed usage to the store.
func (b *Budget) Flush(ctx context.Context) error {
	b.mu.Lock()
	pending := map[types.NamespacedName]leashv1alpha1.TokenUsage{}
	for k, e := range b.entries {
		if e.dirty {
			pending[k] = e.usage
			e.dirty = false
		}
	}
	b.mu.Unlock()

	var errs []error
	for k, u := range pending {
		if err := b.store.Save(ctx, k, u); err != nil {
			errs = append(errs, err)
			b.mu.Lock()
			if e, ok := b.entries[k]; ok {
				e.dirty = true
			}
			b.mu.Unlock()
		}
	}
	return errors.Join(errs...)
}

// Run flushes every interval until ctx ends, then once more.
func (b *Budget) Run(ctx context.Context, interval time.Duration, onError func(error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := b.Flush(flushCtx); err != nil && onError != nil {
				onError(err)
			}
			return
		case <-t.C:
			if err := b.Flush(ctx); err != nil && onError != nil {
				onError(err)
			}
		}
	}
}

// StatusStore writes usage to AgentPolicy status.usage with a merge patch, so it
// never conflicts with the operator's other status fields.
type StatusStore struct {
	Client client.Client
}

func (s *StatusStore) Save(ctx context.Context, key types.NamespacedName, u leashv1alpha1.TokenUsage) error {
	// Spell out every field: zero values must overwrite, and the struct's
	// omitempty tags would drop them from a merge patch.
	patch, err := json.Marshal(map[string]interface{}{
		"status": map[string]interface{}{
			"usage": map[string]interface{}{
				"day":          u.Day,
				"inputTokens":  u.InputTokens,
				"outputTokens": u.OutputTokens,
				"totalTokens":  u.TotalTokens,
				"exhausted":    u.Exhausted,
			},
		},
	})
	if err != nil {
		return err
	}
	p := &leashv1alpha1.AgentPolicy{}
	p.Name, p.Namespace = key.Name, key.Namespace
	return client.IgnoreNotFound(s.Client.Status().Patch(ctx, p, client.RawPatch(types.MergePatchType, patch)))
}
