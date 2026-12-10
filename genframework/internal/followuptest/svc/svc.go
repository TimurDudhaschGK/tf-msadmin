// Package svc is an in-memory stand-in for cmdlet bindings, used to exercise a
// generated resource whose Create follows New-* with a Set-* (see
// genframework Resource.SetAfterCreate). New-Widget takes only the name;
// Set-Widget takes the settings; Get-Widget returns them, except Publish, which
// is write-only. Writes are visible to the next read. Calls records the order
// of the cmdlets.
package svc

import (
	"context"
	"sync"
)

// Result is what every cmdlet returns.
type Result struct{ Value []map[string]any }

// Delta removes values from a list a Set-Widget would not clear with [].
type Delta struct{ Remove []string }

type NewWidgetParams struct{ Name string }

type GetWidgetParams struct{ Identity string }

type SetWidgetParams struct {
	Identity    string
	Hidden      *bool
	Aliases     []string
	Owners      []string
	OwnersDelta *Delta
	Publish     *bool
}

type RemoveWidgetParams struct{ Identity string }

type Service struct {
	mu      sync.Mutex
	widgets map[string]map[string]any
	// SetErr, while set, fails every Set-Widget.
	SetErr error
	// Calls are the cmdlets received, in order.
	Calls []string
	// Sets are the Set-Widget calls received, the failed ones included.
	Sets []SetWidgetParams
	// Published is what -Publish was last applied as, by identity. No read
	// returns it.
	Published map[string]bool
}

func (s *Service) NewWidget(_ context.Context, p NewWidgetParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, "New-Widget")
	if s.widgets == nil {
		s.widgets = map[string]map[string]any{}
	}
	s.widgets[p.Name] = map[string]any{"Identity": p.Name, "Guid": "guid-" + p.Name, "Name": p.Name, "Hidden": false}
	return Result{Value: []map[string]any{s.copyOf(p.Name)}}, nil
}

func (s *Service) GetWidget(_ context.Context, p GetWidgetParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, "Get-Widget")
	if s.widgets[p.Identity] == nil {
		return Result{}, nil
	}
	return Result{Value: []map[string]any{s.copyOf(p.Identity)}}, nil
}

func (s *Service) SetWidget(_ context.Context, p SetWidgetParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, "Set-Widget")
	s.Sets = append(s.Sets, p)
	if s.SetErr != nil {
		return Result{}, s.SetErr
	}
	w := s.widgets[p.Identity]
	if w == nil {
		return Result{}, nil
	}
	if p.Hidden != nil {
		w["Hidden"] = *p.Hidden
	}
	if p.Aliases != nil {
		w["Aliases"] = append([]string{}, p.Aliases...)
	}
	if len(p.Owners) > 0 { // an empty list is ignored: clearing takes a delta
		w["Owners"] = append([]string{}, p.Owners...)
	}
	if p.OwnersDelta != nil {
		var kept []string
		for _, o := range stringsOf(w["Owners"]) {
			if !contains(p.OwnersDelta.Remove, o) {
				kept = append(kept, o)
			}
		}
		w["Owners"] = kept
	}
	if p.Publish != nil {
		if s.Published == nil {
			s.Published = map[string]bool{}
		}
		s.Published[p.Identity] = *p.Publish
	}
	return Result{}, nil
}

func (s *Service) RemoveWidget(_ context.Context, p RemoveWidgetParams) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, "Remove-Widget")
	delete(s.widgets, p.Identity)
	return Result{}, nil
}

func (s *Service) copyOf(identity string) map[string]any {
	out := map[string]any{}
	for k, v := range s.widgets[identity] {
		out[k] = v
	}
	return out
}

func stringsOf(v any) []string {
	out, _ := v.([]string)
	return out
}

func contains(list []string, v string) bool {
	for _, e := range list {
		if e == v {
			return true
		}
	}
	return false
}
