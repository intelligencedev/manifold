package runindex

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
)

// call is a finished tool call in the events of a run.
func call(second float64, tool string, args any, result string) []durable.Event {
	raw, _ := json.Marshal(args)
	id := tool + time.Duration(second).String()
	return []durable.Event{
		chatEvent(second, "tool_start", map[string]any{"tool_name": tool, "tool_id": id, "args": string(raw)}),
		chatEvent(second+1, "tool_result", map[string]any{"tool_id": id, "data": result}),
	}
}

func TestBuildChanges(t *testing.T) {
	t.Parallel()
	patch := "*** Begin Patch\n*** Add File: new.go\n+package a\n*** Update File: old.go\n@@\n keep\n-one\n+two\n*** Update File: from.go\n*** Move to: to.go\n@@\n-a\n+b\n*** Delete File: gone.go\n*** End Patch"
	for name, tc := range map[string]struct {
		tool   string
		args   any
		result string
		want   []Change
	}{
		"an edit": {"file_edit", map[string]any{"path": "a.go", "old_content": " x", "new_content": "y "}, `{"ok":true}`,
			[]Change{{Path: "a.go", Did: "changed", Edits: []Edit{{" x", "y "}}, Undo: true}}},
		"an edit of every match": {"file_edit", map[string]any{"path": "a.go", "old_content": "x", "new_content": "y", "replace_all": true}, "",
			[]Change{{Path: "a.go", Did: "changed", Edits: []Edit{{"x", "y"}}}}},
		"a whole file": {"file_write", map[string]any{"path": "a.md", "content": "Hi\n"}, "",
			[]Change{{Path: "a.md", Did: "wrote", Edits: []Edit{{"", "Hi\n"}}}}},
		"a picture": {"file_write", map[string]any{"path": "a.png", "content": "iVBO", "encoding": "base64"}, "",
			[]Change{{Path: "a.png", Did: "wrote"}}},
		"a range of lines": {"file_patch", map[string]any{"path": "a.go", "content": "z"}, "",
			[]Change{{Path: "a.go", Did: "changed", Edits: []Edit{{"", "z"}}}}},
		"a deletion": {"file_delete", map[string]any{"path": "a.go"}, "", []Change{{Path: "a.go", Did: "deleted"}}},
		"a patch": {"apply_patch", map[string]any{"patch": patch}, "", []Change{
			{Path: "new.go", Did: "added", Edits: []Edit{{"", "package a\n"}}, Undo: true},
			{Path: "old.go", Did: "changed", Edits: []Edit{{"keep\none", "keep\ntwo"}}, Undo: true},
			{Path: "to.go", Did: "moved", Edits: []Edit{{"a", "b"}}},
			{Path: "gone.go", Did: "deleted"},
		}},
		"a rehearsal":       {"apply_patch", map[string]any{"patch": patch, "dry_run": true}, "", nil},
		"a broken patch":    {"apply_patch", map[string]any{"patch": "nonsense"}, "", nil},
		"a failed call":     {"file_edit", map[string]any{"path": "a.go"}, `{"ok":false}`, nil},
		"no path":           {"file_write", map[string]any{"content": "x"}, "", nil},
		"something else":    {"file_read", map[string]any{"path": "a.go"}, "", nil},
		"too much to show":  {"file_edit", map[string]any{"path": "a.go", "old_content": strings.Repeat("x", maxEditBytes), "new_content": "y"}, "", []Change{{Path: "a.go", Did: "changed"}}},
		"unreadable inputs": {"file_edit", "text", "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for i := range tc.want {
				tc.want[i].Agent, tc.want[i].At = "lead", at(2)
			}
			got := BuildChanges(call(1, tc.tool, tc.args, tc.result), "lead")
			assert.ElementsMatch(t, tc.want, got)
		})
	}
}

func TestBuildChangesNamesTheAgent(t *testing.T) {
	t.Parallel()
	args := `{"path":"a.go"}`
	changes := BuildChanges([]durable.Event{
		agentStart(1, "tester", "a", "t"),
		chatEvent(2, "agent_tool_start", map[string]any{"call_id": "a", "tool_name": "file_delete", "tool_id": "1", "args": args}),
		chatEvent(3, "agent_tool_result", map[string]any{"call_id": "a", "tool_id": "1"}),
		chatEvent(4, "tool_start", map[string]any{"tool_name": "file_delete", "tool_id": "1", "args": args}),
	}, "")
	require.Len(t, changes, 1, "a call without a result is not told")
	assert.Equal(t, "tester", changes[0].Agent)
}

func TestIndexChanges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, key := range []string{"done", "waiting"} {
		for _, event := range call(1, "file_delete", map[string]any{"path": key + ".go"}, "") {
			_, err := f.store.AppendTaskEvent(t.Context(), f.ids[key], event.Name, event.Payload)
			require.NoError(t, err)
		}
	}
	read := func() map[string]Change {
		changes, err := f.index.Changes(t.Context(), user, "p1")
		require.NoError(t, err)
		got := map[string]Change{}
		for _, change := range changes {
			got[change.Path] = change
		}
		return got
	}
	got := read()
	require.Len(t, got, 2)
	assert.Equal(t, "What changed?", got["done.go"].Run)
	assert.Equal(t, f.ids["waiting"], got["waiting.go"].RunID)
	assert.Equal(t, "minifold", got["waiting.go"].Agent)
	assert.Equal(t, got, read(), "a finished run reads the same from its copy")

	other, err := f.index.Changes(t.Context(), user, "p2")
	require.NoError(t, err)
	assert.Empty(t, other)
	none, err := Index{}.Changes(t.Context(), user, "p1")
	require.NoError(t, err)
	assert.Empty(t, none)
}

func TestChangesHandler(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	allowed := true
	handler := ChangesHandler(Deps{
		Index: f.index,
		Authorize: func(w http.ResponseWriter, _ *http.Request) (int64, bool) {
			if !allowed {
				w.WriteHeader(http.StatusUnauthorized)
			}
			return user, allowed
		},
		WriteJSON: func(w http.ResponseWriter, status int, value any) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(value)
		},
		WriteError: func(w http.ResponseWriter, _ error) { w.WriteHeader(http.StatusInternalServerError) },
	})
	ask := func(method, query string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler(recorder, httptest.NewRequestWithContext(t.Context(), method, ChangesPath+query, nil))
		return recorder
	}
	answer := ask(http.MethodGet, "?project=p1")
	assert.Equal(t, http.StatusOK, answer.Code)
	assert.JSONEq(t, `{"changes":[]}`, answer.Body.String())
	assert.Equal(t, http.StatusBadRequest, ask(http.MethodGet, "").Code)
	assert.Equal(t, http.StatusMethodNotAllowed, ask(http.MethodPost, "?project=p1").Code)
	allowed = false
	assert.Equal(t, http.StatusUnauthorized, ask(http.MethodGet, "?project=p1").Code)
}
