package ops

import (
	"testing"

	"manifold/internal/studio/model"
)

// A MIDI mapping edited after a clone must not reach back into the earlier
// document. Settings is a value struct, so it was copied for free until it
// carried a slice.
func TestCloneIsolatesMidiMap(t *testing.T) {
	t.Parallel()

	original := model.NewProject("p", "song")
	original.Settings.MidiMap = []model.MidiMapping{
		{ID: "m1", Controller: 74, Target: model.MidiTarget{Kind: "param", Node: "n", Param: "cutoff"}},
	}

	copied := clone(original)
	copied.Settings.MidiMap[0].Controller = 1

	if original.Settings.MidiMap[0].Controller != 74 {
		t.Fatalf("editing the clone changed the original: got %d", original.Settings.MidiMap[0].Controller)
	}
}

// nil and empty are different to reflect.DeepEqual, which undo round-trip tests
// use, and identical in JSON — so collapsing them shows up as "the inverse did
// not restore the document" with no visible difference in the data.
func TestCloneKeepsNilMidiMapNil(t *testing.T) {
	t.Parallel()

	original := model.NewProject("p", "song")
	if got := clone(original).Settings.MidiMap; got != nil {
		t.Fatalf("nil map became %#v", got)
	}
}
