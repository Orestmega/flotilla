package api

import (
	"fmt"
	"sort"
	"strings"
)

// MatchLabels reports whether every key/value in selector is present in labels.
// An empty selector matches everything.
func MatchLabels(selector, labels map[string]string) bool {
	for k, v := range selector {
		if lv, ok := labels[k]; !ok || lv != v {
			return false
		}
	}
	return true
}

// Requirement is a single clause of a label selector query.
type Requirement struct {
	Key   string
	Op    string // "=", "!=", "exists", "!exists"
	Value string
}

// Selector is a parsed label selector query such as "app=web,tier!=db,canary".
type Selector []Requirement

// ParseSelector parses a comma-separated selector query.
func ParseSelector(s string) (Selector, error) {
	var sel Selector
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var r Requirement
		switch {
		case strings.Contains(part, "!="):
			kv := strings.SplitN(part, "!=", 2)
			r = Requirement{Key: kv[0], Op: "!=", Value: kv[1]}
		case strings.Contains(part, "=="):
			kv := strings.SplitN(part, "==", 2)
			r = Requirement{Key: kv[0], Op: "=", Value: kv[1]}
		case strings.Contains(part, "="):
			kv := strings.SplitN(part, "=", 2)
			r = Requirement{Key: kv[0], Op: "=", Value: kv[1]}
		case strings.HasPrefix(part, "!"):
			r = Requirement{Key: part[1:], Op: "!exists"}
		default:
			r = Requirement{Key: part, Op: "exists"}
		}
		r.Key = strings.TrimSpace(r.Key)
		r.Value = strings.TrimSpace(r.Value)
		if r.Key == "" {
			return nil, fmt.Errorf("invalid selector clause %q", part)
		}
		sel = append(sel, r)
	}
	return sel, nil
}

// Matches reports whether labels satisfy every requirement.
func (s Selector) Matches(labels map[string]string) bool {
	for _, r := range s {
		v, ok := labels[r.Key]
		switch r.Op {
		case "=":
			if !ok || v != r.Value {
				return false
			}
		case "!=":
			if ok && v == r.Value {
				return false
			}
		case "exists":
			if !ok {
				return false
			}
		case "!exists":
			if ok {
				return false
			}
		}
	}
	return true
}

// FormatLabels renders labels as "a=b,c=d" in a stable order.
func FormatLabels(m map[string]string) string {
	if len(m) == 0 {
		return "<none>"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + m[k]
	}
	return strings.Join(parts, ",")
}

// ParseLabels parses "a=b,c=d" into a map.
func ParseLabels(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 || kv[0] == "" {
			return nil, fmt.Errorf("invalid label %q, expected key=value", part)
		}
		out[strings.TrimSpace(kv[0])] = strings.TrimSpace(kv[1])
	}
	return out, nil
}
