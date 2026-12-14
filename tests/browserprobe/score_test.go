package browserprobe

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMatchedMeasurements(t *testing.T) {
	var rows []attempt
	for id := 0; id < 40; id++ {
		for i := 1; i <= 3; i++ {
			r := attempt{Task: fmt.Sprintf("fixture-%d", id), Repeat: i, Model: "scripted", Route: "fake", Budget: "test", Variant: "full", Outcome: "verified", Input: 100, WallMS: 250, BrokerMS: 5}
			rows = append(rows, r)
			r.Variant = "compact"
			r.Input = 70
			if id == 0 {
				r.Outcome = "failed"
			}
			rows = append(rows, r)
		}
	}
	m, err := compare(rows)
	require.NoError(t, err)
	require.Equal(t, 117, m.Compact.Verified)
	require.EqualValues(t, 210, m.Compact.UnsuccessfulInput)
	require.InDelta(t, .3, *m.MedianInputReduction, .001)
	require.InDelta(t, -.025, m.SuccessDelta, .001)
	require.Less(t, m.Paired95[0], m.SuccessDelta)
	_, err = compare(rows[:239])
	require.Error(t, err)
	rows[1] = rows[3]
	_, err = compare(rows)
	require.Error(t, err)
}
