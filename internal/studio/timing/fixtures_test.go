package timing

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The fixtures in testdata/ are executed by this suite and by the TypeScript
// suite in web/agentd-ui/tests/studio/time.spec.ts. They are the contract that
// keeps the two implementations from drifting; see testdata/README.md.

func loadFixture(t *testing.T, name string, target any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, target))
}

func TestTempoFixtures(t *testing.T) {
	t.Parallel()

	var fixture struct {
		Cases []struct {
			Name     string       `json:"name"`
			TempoMap []TempoEvent `json:"tempo_map"`
			Points   []struct {
				Tick    int     `json:"tick"`
				Seconds float64 `json:"seconds"`
			} `json:"points"`
		} `json:"cases"`
	}
	loadFixture(t, "tempo.json", &fixture)
	require.NotEmpty(t, fixture.Cases)

	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			m := NewTempoMap(tc.TempoMap)
			for _, point := range tc.Points {
				require.InDelta(t, point.Seconds, m.SecondsAt(point.Tick), 1e-9,
					"SecondsAt(%d)", point.Tick)
				require.InDelta(t, float64(point.Tick), m.TickAt(point.Seconds), 1e-6,
					"TickAt(%v) round trip", point.Seconds)
			}
		})
	}
}

func TestMeterFixtures(t *testing.T) {
	t.Parallel()

	var fixture struct {
		Cases []struct {
			Name       string          `json:"name"`
			Signatures []TimeSignature `json:"signatures"`
			Points     []struct {
				Tick       int    `json:"tick"`
				Bar        int    `json:"bar"`
				Beat       int    `json:"beat"`
				TickInBeat int    `json:"tick_in_beat"`
				Formatted  string `json:"formatted"`
			} `json:"points"`
		} `json:"cases"`
	}
	loadFixture(t, "meter.json", &fixture)
	require.NotEmpty(t, fixture.Cases)

	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			m := NewMeterMap(tc.Signatures)
			for _, point := range tc.Points {
				got := m.PositionAt(point.Tick)
				require.Equal(t, point.Bar, got.Bar, "bar at tick %d", point.Tick)
				require.Equal(t, point.Beat, got.Beat, "beat at tick %d", point.Tick)
				require.Equal(t, point.TickInBeat, got.Tick, "tick-in-beat at tick %d", point.Tick)
				require.Equal(t, point.Formatted, got.Format())

				// Round trip: the position must map back to the same tick.
				require.Equal(t, point.Tick, m.TickAtPosition(got))

				// And the formatted form must parse back to the same position.
				parsed, err := ParsePosition(point.Formatted)
				require.NoError(t, err)
				require.Equal(t, got, parsed)
			}
		})
	}
}

func TestQuantizeFixtures(t *testing.T) {
	t.Parallel()

	var fixture struct {
		Grid []struct {
			Name     string `json:"name"`
			Division int    `json:"division"`
			Triplet  bool   `json:"triplet"`
			Dotted   bool   `json:"dotted"`
			Ticks    int    `json:"ticks"`
		} `json:"grid"`
		Cases []struct {
			Name     string  `json:"name"`
			Tick     int     `json:"tick"`
			Grid     int     `json:"grid"`
			Strength float64 `json:"strength"`
			Swing    float64 `json:"swing"`
			Want     int     `json:"want"`
		} `json:"cases"`
	}
	loadFixture(t, "quantize.json", &fixture)
	require.NotEmpty(t, fixture.Grid)
	require.NotEmpty(t, fixture.Cases)

	for _, g := range fixture.Grid {
		t.Run("grid/"+g.Name, func(t *testing.T) {
			require.Equal(t, g.Ticks, GridTicks(g.Division, g.Triplet, g.Dotted))
		})
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			require.Equal(t, tc.Want, Quantize(tc.Tick, tc.Grid, tc.Strength, tc.Swing))
		})
	}
}
