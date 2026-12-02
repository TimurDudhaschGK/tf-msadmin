// Package resourcex holds framework-level helpers shared by generated and
// hand-written Microsoft admin provider resources.
package resourcex

import (
	"context"

	"github.com/terraprovider/go-msadmin/consistency"
)

// RetryWrite runs do, retrying while retryable(err) reports true, until it
// succeeds or the budget is exhausted. It exists because a write against a
// companion cmdlet (e.g. Update-<Noun>Member) issued right after a create can
// fail "not found" until the object propagates across backend sessions, even
// once the main object is already readable. On budget exhaustion it returns the
// last retryable error; a non-retryable error is returned immediately.
func RetryWrite(ctx context.Context, cfg consistency.Config, do func(context.Context) error, retryable func(error) bool) error {
	var last error
	_, ok, err := consistency.RetryUntil(ctx, cfg, func(ctx context.Context) (struct{}, bool, error) {
		if e := do(ctx); e != nil {
			last = e
			if retryable(e) {
				return struct{}{}, false, nil // retry
			}
			return struct{}{}, false, e // fatal
		}
		return struct{}{}, true, nil // success
	}, nil)
	if err != nil {
		return err
	}
	if !ok {
		return last
	}
	return nil
}

// RetryWriteCall is RetryWrite for a bindings call that returns a result: it
// runs call(ctx, p) under the same retry policy and returns the result of the
// last attempt. Generated Create/Update use it (with isNotFound) for the main
// New-/Set- write, so a write that references an object created moments earlier
// in the same apply (e.g. Set-OrganizationConfig -DefaultAuthenticationPolicy,
// New-SafeLinksRule -SafeLinksPolicy) rides out directory replication lag
// instead of failing with ManagementObjectNotFoundException.
func RetryWriteCall[P, T any](ctx context.Context, cfg consistency.Config, call func(context.Context, P) (T, error), p P, retryable func(error) bool) (T, error) {
	var res T
	err := RetryWrite(ctx, cfg, func(ctx context.Context) error {
		var e error
		res, e = call(ctx, p)
		return e
	}, retryable)
	return res, err
}

// ReflectedReads is how many consecutive reads must reflect a write before
// LoadUntil accepts it. Each extra read costs one consistency delay (4 s by
// default) on an Update.
const ReflectedReads = 2

// LoadUntil reads a resource, tolerating the eventual consistency of the
// Microsoft admin APIs:
//
//   - It retries until the object is visible (rides out post-create lag) — a
//     get returning present=false is retried for the consistency budget.
//   - When reflected != nil (used after an update), it additionally retries
//     until ReflectedReads consecutive reads reflect the written values, so
//     write-propagation lag does not surface as spurious drift on the next plan.
//     One matching read is not enough: reads are served by different domain
//     controllers, and right after a write some still return the old value
//     (seen live for about 10 s on Set-AuthenticationPolicy), so the next
//     plan's refresh could still read it.
//   - If the object is present but never reflects within the budget, the
//     last-seen (stale) value is still returned with present=true — the caller's
//     reconcile step makes the configured fields authoritative — so the resource
//     is never wrongly dropped from state.
//
// It returns present=false only when the object was never seen within the
// window (really gone), and a non-nil error only on a fatal get error.
func LoadUntil[T any](ctx context.Context, cfg consistency.Config, get consistency.Getter[T], reflected func(T) bool) (T, bool, error) {
	return LoadUntilN(ctx, cfg, get, reflected, ReflectedReads)
}

// LoadUntilN is LoadUntil with the number of consecutive reflecting reads
// given by the caller (values below 1 count as 1). Generated Updates raise it
// above ReflectedReads for attributes whose reads flap between old and new for
// longer than two reads (Attribute.SettleReads), e.g. RecipientTypeDetails after
// Set-Mailbox -Type. The reads still share cfg's budget, so a count close to
// cfg.Attempts leaves little room for lag before the first reflecting read.
func LoadUntilN[T any](ctx context.Context, cfg consistency.Config, get consistency.Getter[T], reflected func(T) bool, reads int) (T, bool, error) {
	if reads < 1 {
		reads = 1
	}
	var lastSeen T
	seen := false
	streak := 0 // consecutive reads that reflect the write
	wrapped := func(ctx context.Context) (T, bool, error) {
		v, present, err := get(ctx)
		if err != nil {
			return v, false, err
		}
		if present {
			lastSeen = v
			seen = true
		} else {
			streak = 0
		}
		return v, present, nil
	}
	pred := reflected
	if reflected != nil {
		pred = func(v T) bool {
			if !reflected(v) {
				streak = 0
				return false
			}
			streak++
			return streak >= reads
		}
	}
	v, ok, err := consistency.RetryUntil(ctx, cfg, wrapped, pred)
	if err != nil {
		var zero T
		return zero, false, err
	}
	if ok {
		return v, true, nil
	}
	if seen {
		return lastSeen, true, nil // present but not reflected: stale-but-exists
	}
	var zero T
	return zero, false, nil // never seen: really gone
}
