package skillstate

import (
	"encoding/json"
	"maps"
	"slices"
)

// State is the execution state sigma. It is owned by the runtime and carries
// value semantics: every accessor hands back a deep copy, and applying a patch
// produces a new State rather than mutating the receiver. A model response can
// therefore never reach into live state.
type State struct {
	data    map[string]any
	version int
}

// NewState seeds a state from an initial document. The document is copied, so
// later mutation of initial does not reach the state.
func NewState(initial map[string]any) State {
	return State{data: copyMap(initial)}
}

// RestoreState rebuilds a state from a persisted snapshot, keeping the version
// counter so a resumed run continues its numbering rather than restarting it.
func RestoreState(data map[string]any, version int) State {
	if version < 0 {
		version = 0
	}
	return State{data: copyMap(data), version: version}
}

// Snapshot returns a deep copy of the state document.
func (s State) Snapshot() map[string]any {
	return copyMap(s.data)
}

// Version counts how many patches have been applied.
func (s State) Version() int { return s.version }

// Len reports the number of top-level keys.
func (s State) Len() int { return len(s.data) }

// Keys returns the top-level keys in sorted order.
func (s State) Keys() []string {
	return slices.Sorted(maps.Keys(s.data))
}

// Bytes renders the state as compact JSON. Go sorts map keys when marshaling,
// so the encoding is stable across steps and safe to diff or cache on.
func (s State) Bytes() []byte {
	data := s.data
	if data == nil {
		data = map[string]any{}
	}
	out, err := json.Marshal(data)
	if err != nil {
		// State only ever holds decoded JSON values, so this is unreachable.
		return []byte("{}")
	}
	return out
}

func (s State) String() string { return string(s.Bytes()) }

// Patch is the state delta produced by one model step.
type Patch map[string]any

// Apply merges a patch into the state and returns the result, following RFC
// 7386 merge-patch semantics: an omitted key keeps its value, a null value
// deletes the key, objects merge recursively, and every other value -- arrays
// included -- replaces wholesale.
//
// Apply is total. Every check that can reject a patch lives in Validator, which
// owns the merge for that reason.
func Apply(s State, p Patch) State {
	if len(p) == 0 {
		return State{data: copyMap(s.data), version: s.version}
	}
	return State{
		data:    mergeMap(s.data, p),
		version: s.version + 1,
	}
}

func mergeMap(dst map[string]any, patch map[string]any) map[string]any {
	out := copyMap(dst)
	if out == nil {
		out = make(map[string]any, len(patch))
	}
	for key, value := range patch {
		if value == nil {
			delete(out, key)
			continue
		}
		sub, ok := value.(map[string]any)
		if !ok {
			out[key] = copyValue(value)
			continue
		}
		if existing, ok := out[key].(map[string]any); ok {
			out[key] = mergeMap(existing, sub)
			continue
		}
		// RFC 7386: merging an object over a non-object yields the object with
		// its null members stripped rather than a merge.
		out[key] = mergeMap(nil, sub)
	}
	return out
}

func copyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = copyValue(value)
	}
	return out
}

func copyValue(in any) any {
	switch typed := in.(type) {
	case map[string]any:
		return copyMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = copyValue(item)
		}
		return out
	default:
		return in
	}
}
