package skillstate

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplyMergeSemantics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		state map[string]any
		patch Patch
		want  map[string]any
	}{
		{
			name:  "adds a new key",
			state: map[string]any{"a": "1"},
			patch: Patch{"b": "2"},
			want:  map[string]any{"a": "1", "b": "2"},
		},
		{
			name:  "omitted keys survive",
			state: map[string]any{"a": "1", "b": "2"},
			patch: Patch{"a": "9"},
			want:  map[string]any{"a": "9", "b": "2"},
		},
		{
			name:  "null deletes a key",
			state: map[string]any{"a": "1", "b": "2"},
			patch: Patch{"b": nil},
			want:  map[string]any{"a": "1"},
		},
		{
			name:  "deleting an absent key is a no-op",
			state: map[string]any{"a": "1"},
			patch: Patch{"missing": nil},
			want:  map[string]any{"a": "1"},
		},
		{
			name:  "nested objects merge key by key",
			state: map[string]any{"inv": map[string]any{"s1": "box", "s2": "crate"}},
			patch: Patch{"inv": map[string]any{"s3": "pallet"}},
			want:  map[string]any{"inv": map[string]any{"s1": "box", "s2": "crate", "s3": "pallet"}},
		},
		{
			name:  "nested null deletes only that entry",
			state: map[string]any{"inv": map[string]any{"s1": "box", "s2": "crate"}},
			patch: Patch{"inv": map[string]any{"s2": nil}},
			want:  map[string]any{"inv": map[string]any{"s1": "box"}},
		},
		{
			name: "deep nesting merges recursively",
			state: map[string]any{
				"repo": map[string]any{"branches": map[string]any{"main": "green", "dev": "red"}},
			},
			patch: Patch{
				"repo": map[string]any{"branches": map[string]any{"dev": "green"}},
			},
			want: map[string]any{
				"repo": map[string]any{"branches": map[string]any{"main": "green", "dev": "green"}},
			},
		},
		{
			name:  "arrays replace wholesale",
			state: map[string]any{"flags": []any{"a", "b", "c"}},
			patch: Patch{"flags": []any{"z"}},
			want:  map[string]any{"flags": []any{"z"}},
		},
		{
			name:  "object over a scalar strips null members",
			state: map[string]any{"a": "scalar"},
			patch: Patch{"a": map[string]any{"keep": "1", "drop": nil}},
			want:  map[string]any{"a": map[string]any{"keep": "1"}},
		},
		{
			name:  "scalar replaces an object",
			state: map[string]any{"a": map[string]any{"x": "1"}},
			patch: Patch{"a": "scalar"},
			want:  map[string]any{"a": "scalar"},
		},
		{
			name:  "empty patch is a no-op",
			state: map[string]any{"a": "1"},
			patch: Patch{},
			want:  map[string]any{"a": "1"},
		},
		{
			name:  "patch seeds an empty state",
			state: nil,
			patch: Patch{"a": "1"},
			want:  map[string]any{"a": "1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := Apply(NewState(tt.state), tt.patch)
			require.Equal(t, tt.want, got.Snapshot())
		})
	}
}

func TestApplyDoesNotMutateInput(t *testing.T) {
	t.Parallel()

	original := map[string]any{
		"inv":   map[string]any{"s1": "box"},
		"flags": []any{"a"},
	}
	state := NewState(original)
	next := Apply(state, Patch{
		"inv":   map[string]any{"s1": nil, "s2": "crate"},
		"flags": []any{"b"},
	})

	require.Equal(t, map[string]any{"s1": "box"}, state.Snapshot()["inv"], "prior state must be untouched")
	require.Equal(t, map[string]any{"s2": "crate"}, next.Snapshot()["inv"])
	require.Equal(t, map[string]any{"s1": "box"}, original["inv"], "seed document must be untouched")
}

func TestStateSnapshotIsDeepCopy(t *testing.T) {
	t.Parallel()

	state := NewState(map[string]any{"inv": map[string]any{"s1": "box"}})
	snapshot := state.Snapshot()
	snapshot["inv"].(map[string]any)["s1"] = "tampered"
	snapshot["added"] = true

	require.Equal(t, map[string]any{"inv": map[string]any{"s1": "box"}}, state.Snapshot())
}

func TestStateVersionCountsAppliedPatches(t *testing.T) {
	t.Parallel()

	state := NewState(nil)
	require.Equal(t, 0, state.Version())

	state = Apply(state, Patch{"a": "1"})
	require.Equal(t, 1, state.Version())

	// An empty patch is not a transition.
	state = Apply(state, Patch{})
	require.Equal(t, 1, state.Version())

	state = Apply(state, Patch{"a": nil})
	require.Equal(t, 2, state.Version())
	require.Empty(t, state.Snapshot())
}

func TestStateBytesIsStableAndCompact(t *testing.T) {
	t.Parallel()

	first := NewState(map[string]any{"b": 2.0, "a": 1.0})
	second := NewState(map[string]any{"a": 1.0, "b": 2.0})

	require.Equal(t, `{"a":1,"b":2}`, string(first.Bytes()))
	require.Equal(t, string(first.Bytes()), string(second.Bytes()), "key order must not depend on insertion order")
	require.Equal(t, "{}", string(NewState(nil).Bytes()))
}

func TestStateKeys(t *testing.T) {
	t.Parallel()

	state := NewState(map[string]any{"c": 1, "a": 2, "b": 3})
	require.Equal(t, []string{"a", "b", "c"}, state.Keys())
	require.Equal(t, 3, state.Len())
}
