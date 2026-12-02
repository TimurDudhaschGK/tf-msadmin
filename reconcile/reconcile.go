// Package reconcile holds the state-reconciliation rule shared by every
// Microsoft admin provider resource.
//
// The admin APIs are eventually consistent and sometimes normalise written
// values, so a read-back immediately after a create/update can disagree with
// the value the operator configured. Terraform rejects that as "inconsistent
// result after apply" for known planned values. The rule is therefore: for any
// attribute that was explicitly configured (known in the plan), the configured
// value is authoritative and must not be clobbered by the read; only
// computed/unset attributes take their freshly-read value.
package reconcile

import (
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// KeepStr returns the configured value when it is known (explicitly set in the
// plan), otherwise the freshly-read value.
func KeepStr(cfg, read types.String) types.String {
	if !cfg.IsNull() && !cfg.IsUnknown() {
		return cfg
	}
	return read
}

// KeepSet is KeepStr for set attributes.
func KeepSet(cfg, read types.Set) types.Set {
	if !cfg.IsNull() && !cfg.IsUnknown() {
		return cfg
	}
	return read
}

// KeepBool is KeepStr for bool attributes.
func KeepBool(cfg, read types.Bool) types.Bool {
	if !cfg.IsNull() && !cfg.IsUnknown() {
		return cfg
	}
	return read
}

// KeepInt64 is KeepStr for int64 attributes.
func KeepInt64(cfg, read types.Int64) types.Int64 {
	if !cfg.IsNull() && !cfg.IsUnknown() {
		return cfg
	}
	return read
}

// KeepList is KeepStr for list attributes.
func KeepList(cfg, read types.List) types.List {
	if !cfg.IsNull() && !cfg.IsUnknown() {
		return cfg
	}
	return read
}

// KeepStrFold returns the prior (state) value when the freshly-read value
// differs from it only in the letter case of an enum identifier (see
// SameEnumFold), otherwise the freshly-read value. It is applied on refresh
// (Read), where no configuration is available: the cmdlets accept enum-like
// strings case-insensitively but echo their own casing ("MODERATE" written,
// "Moderate" read), so storing the read-back verbatim makes every plan show a
// case-only update. A real change still comes through, and so does a case-only
// change of anything that is not an identifier (a regex `\d` -> `\D`, a URL, a
// description, JSON).
//
// ponytail: an alphanumeric secret or key looks like an identifier, so a
// case-only change of one made outside Terraform is not detected. Add a
// per-attribute opt-out if a frontend needs it.
func KeepStrFold(prior, read types.String) types.String {
	if prior.IsNull() || prior.IsUnknown() || read.IsNull() || read.IsUnknown() {
		return read
	}
	if SameEnumFold(prior.ValueString(), read.ValueString()) {
		return prior
	}
	return read
}

// SameEnumFold reports whether a and b are equal, or differ only in letter case
// while both look like enum identifiers (a letter, then letters, digits or
// underscores: "MODERATE", "MimeHtml", "Use_Default"). Anything else is
// compared exactly, because its case can carry meaning: regexes (`\d` vs `\D`),
// URL paths, tokens with punctuation, JSON, free text with spaces.
func SameEnumFold(a, b string) bool {
	if a == b {
		return true
	}
	return isEnumIdent(a) && isEnumIdent(b) && strings.EqualFold(a, b)
}

func isEnumIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		case i > 0 && (r >= '0' && r <= '9' || r == '_'):
		default:
			return false
		}
	}
	return true
}

// ReflectsFields returns a predicate that reports whether a read-back object
// reflects the given configured string values (keyed by API field name). Only
// known (explicitly configured) values are checked; null/unknown are ignored.
// Used to wait out write-propagation lag after an update. Values are compared
// with SameEnumFold: a service that echoes its own casing of an enum value
// ("Moderate" for a written "MODERATE") has applied the write, and an exact
// comparison would spend the whole consistency budget waiting for it. Other
// strings are compared exactly, so a stale `\d` does not count as a written
// `\D`.
func ReflectsFields(want map[string]types.String, get func(obj map[string]any, field string) string) func(map[string]any) bool {
	return func(obj map[string]any) bool {
		for field, v := range want {
			if v.IsNull() || v.IsUnknown() {
				continue
			}
			if !SameEnumFold(get(obj, field), v.ValueString()) {
				return false
			}
		}
		return true
	}
}
