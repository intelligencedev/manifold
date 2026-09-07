package ops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/studio/model"
)

// The fixtures in testdata/ are executed by this suite and by the TypeScript
// suite in web/agentd-ui/tests/studio/ops.spec.ts. They are the contract that
// keeps the two reducers from drifting; see testdata/README.md.
//
// A case is either:
//   - a success case, giving expect_doc and expect_inverse, or
//   - a rejection case, giving expect_error (a substring of the message).

type conformanceCase struct {
	Name string `json:"name"`
	// Why records what the case is protecting. Fixtures outlive the person who
	// wrote them, and a bare input/output pair does not say what breaking it
	// would mean.
	Why           string          `json:"why"`
	Doc           json.RawMessage `json:"doc"`
	Ops           []Op            `json:"ops"`
	ExpectDoc     json.RawMessage `json:"expect_doc,omitempty"`
	ExpectInverse []Op            `json:"expect_inverse,omitempty"`
	ExpectError   string          `json:"expect_error,omitempty"`
}

func TestConformanceFixtures(t *testing.T) {
	t.Parallel()

	entries, err := os.ReadDir("testdata")
	require.NoError(t, err)

	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			files = append(files, entry.Name())
		}
	}
	// An empty conformance suite reports green while proving nothing, which is
	// worse than no suite at all.
	require.NotEmpty(t, files, "no fixture files found in testdata/")

	total := 0
	for _, file := range files {
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			raw, err := os.ReadFile(filepath.Join("testdata", file))
			require.NoError(t, err)

			var fixture struct {
				Cases []conformanceCase `json:"cases"`
			}
			require.NoError(t, json.Unmarshal(raw, &fixture))
			require.NotEmpty(t, fixture.Cases, "%s has no cases", file)

			for _, tc := range fixture.Cases {
				t.Run(tc.Name, func(t *testing.T) {
					require.NotEmpty(t, tc.Why, "every fixture case must say what it protects")
					runConformanceCase(t, tc)
				})
			}
			total += len(fixture.Cases)
		})
	}
}

func runConformanceCase(t *testing.T, tc conformanceCase) {
	t.Helper()

	var doc model.Project
	require.NoError(t, json.Unmarshal(tc.Doc, &doc), "decode doc")

	got, inverse, err := Apply(doc, tc.Ops...)

	if tc.ExpectError != "" {
		require.Error(t, err)
		require.Contains(t, err.Error(), tc.ExpectError)
		return
	}
	require.NoError(t, err)

	// Compare as decoded JSON rather than as Go values: the TypeScript reducer
	// is held to the same fixture, and only the wire form is common to both.
	require.JSONEq(t, string(tc.ExpectDoc), mustJSON(t, got), "resulting document")

	if tc.ExpectInverse != nil {
		require.JSONEq(t, mustJSON(t, tc.ExpectInverse), mustJSON(t, inverse), "inverse operations")
	}

	// Every success case also has to round-trip, whether or not it declares an
	// expected inverse. This is the property that makes undo trustworthy, so it
	// is checked everywhere rather than only where someone remembered to ask.
	restored, _, err := Apply(got, inverse...)
	require.NoError(t, err, "applying the inverse must succeed")
	require.JSONEq(t, mustJSON(t, doc), mustJSON(t, restored),
		"applying the inverse must restore the original document")
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return string(raw)
}
