// Package engine holds the pure logic of the sync loop: comparing desired and
// live objects, judging health and ordering objects for apply. It has no
// Kubernetes client, so it is easy to test.
package engine

import (
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
)

// Diff compares a desired object with its live counterpart and returns one
// readable line for every field of desired that the cluster does not match.
//
// Only fields present in desired are compared: values added by the API server
// (defaults, status, managed fields) are not drift. The top level "status"
// field and empty values in desired are ignored, and so are false and "" that the cluster leaves out.
func Diff(desired, live map[string]any) []string {
	var out []string
	for _, key := range sortedKeys(desired) {
		if key == fieldStatus {
			continue
		}
		walk(key, desired[key], live[key], &out)
	}
	return out
}

func walk(path string, want, have any, out *[]string) {
	if isEmpty(want) {
		return
	}
	if have == nil {
		// The API server leaves out a field that is false or empty (hostNetwork: false, for one), so a desired
		// false or "" that the cluster does not show is the same thing, not drift.
		if b, ok := want.(bool); (ok && !b) || want == "" {
			return
		}
		*out = append(*out, fmt.Sprintf("%s: missing in cluster (want %s)", path, show(want)))
		return
	}

	switch w := want.(type) {
	case map[string]any:
		h, ok := have.(map[string]any)
		if !ok {
			*out = append(*out, fmt.Sprintf("%s: want an object, cluster has %s", path, show(have)))
			return
		}
		for _, k := range sortedKeys(w) {
			walk(path+"."+k, w[k], h[k], out)
		}
	case []any:
		h, ok := have.([]any)
		if !ok {
			*out = append(*out, fmt.Sprintf("%s: want a list, cluster has %s", path, show(have)))
			return
		}
		if len(w) != len(h) {
			*out = append(*out, fmt.Sprintf("%s: want %d items, cluster has %d", path, len(w), len(h)))
			return
		}
		for i := range w {
			walk(fmt.Sprintf("%s[%d]", path, i), w[i], h[i], out)
		}
	default:
		if !scalarEqual(want, have) {
			*out = append(*out, fmt.Sprintf("%s: want %s, cluster has %s", path, show(want), show(have)))
		}
	}
}

func scalarEqual(a, b any) bool {
	if fa, ok := toFloat(a); ok {
		if fb, ok := toFloat(b); ok {
			return math.Abs(fa-fb) < 1e-9
		}
		return false
	}
	return reflect.DeepEqual(a, b)
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

// isEmpty reports whether a desired value says nothing: nil, empty map or empty list.
func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case map[string]any:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return false
}

func show(v any) string {
	s := fmt.Sprintf("%v", v)
	if len(s) > 60 {
		s = s[:57] + "..."
	}
	return strings.ReplaceAll(s, "\n", " ")
}

func sortedKeys(m map[string]any) []string {
	return slices.Sorted(maps.Keys(m))
}
