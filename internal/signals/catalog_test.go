package signals

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// allEvents holds one value of every event type, in the order of Names.
var allEvents = []Event{
	LaunchStarted{}, LaunchPhaseEnded{}, LaunchEnded{}, SleepStarted{}, WakeObserved{},
	WindowHidden{}, WindowShown{}, LaunchForwarded{}, TrayUnavailable{}, ShutdownStarted{}, SetupStepEnded{},
	RunStarted{}, RunStateChanged{}, RunFirstVisible{}, RunEnded{}, RunInterrupted{},
	AttemptStarted{}, AttemptFirstContent{}, AttemptEnded{}, ToolEnded{}, BrowserEnded{},
}

func TestNamesListsEveryEventOnce(t *testing.T) {
	t.Parallel()

	var got []Name
	for _, e := range allEvents {
		got = append(got, e.Name())
	}
	assert.Equal(t, Names(), got)

	dotted := regexp.MustCompile(`^[a-z]+(\.[a-z_]+)+$`)
	seen := map[Name]bool{}
	for _, name := range Names() {
		assert.False(t, seen[name], "duplicate %s", name)
		seen[name] = true
		assert.Regexp(t, dotted, string(name))
	}
}

func TestCatalogRowsAreCompleteAndConsistent(t *testing.T) {
	t.Parallel()

	name := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)+$`)
	seen := map[string]bool{}
	used := map[Name]bool{}
	for _, s := range Catalog() {
		t.Run(s.Name, func(t *testing.T) {
			require.False(t, seen[s.Name], "duplicate name")
			seen[s.Name] = true
			assert.Regexp(t, name, s.Name)

			assert.NotEmpty(t, s.Producer)
			assert.NotEmpty(t, s.Point)
			assert.NotEmpty(t, s.Consumer)
			assert.NotEmpty(t, s.Rule)
			assert.Contains(t, []Retention{RetainRollup, RetainLive, RetainDetail}, s.Retention)
			assert.Contains(t, []Privacy{PrivacyAggregate, PrivacyScoped}, s.Privacy)

			if s.Aggregation == AggDerived {
				assert.Empty(t, s.Event, "a derived quantity has no source event")
			} else {
				assert.Contains(t, Names(), s.Event)
				used[s.Event] = true
			}

			// The unit is part of the name.
			switch {
			case s.Aggregation == AggCounter && s.Unit == UnitCount:
				assert.True(t, strings.HasSuffix(s.Name, "_total"), "a count ends in _total")
			case s.Aggregation == AggCounter && s.Unit == UnitTokens:
				assert.True(t, strings.HasSuffix(s.Name, "_tokens_total"), "a token counter ends in _tokens_total")
			case s.Aggregation == AggHistogram:
				assert.Equal(t, UnitSeconds, s.Unit, "every histogram shares the duration buckets")
				assert.True(t, strings.HasSuffix(s.Name, "_seconds"))
			case s.Aggregation == AggGauge:
				assert.Equal(t, UnitCount, s.Unit)
				assert.Equal(t, RetainLive, s.Retention, "a gauge is the state of the running process")
			case s.Aggregation == AggRecord:
				assert.Equal(t, PrivacyScoped, s.Privacy, "a per-attempt record is joined by identifiers")
				assert.Equal(t, RetainDetail, s.Retention)
			case s.Aggregation == AggDerived:
				assert.True(t, strings.HasSuffix(s.Name, "_"+string(s.Unit)))
			default:
				t.Errorf("unexpected aggregation %q with unit %q", s.Aggregation, s.Unit)
			}

			// Dimensions are bounded, and none of them is an identifier.
			for _, d := range s.Dimensions {
				assert.NotNil(t, d.Values(), "dimension %s is unknown", d)
				assert.NotRegexp(t, `(^|_)(id|name|path|url)$`, string(d))
			}
			assert.Len(t, slices.Compact(slices.Sorted(slices.Values(s.Dimensions))), len(s.Dimensions), "repeated dimension")
			// A histogram multiplies its buckets by every label value, so it
			// never carries the error code.
			if s.Aggregation == AggHistogram {
				assert.NotContains(t, s.Dimensions, DimErrorCode)
			}
		})
	}

	for _, event := range Names() {
		if event == NameAttemptStarted {
			continue // marks the start of a span; no quantity is read from it
		}
		assert.True(t, used[event], "no catalog row reads %s", event)
	}
}

func TestDimensionValuesAreBounded(t *testing.T) {
	t.Parallel()

	dims := []Dimension{
		DimOperation, DimOutcome, DimErrorCode, DimPhase, DimStep, DimRunState,
		DimResponseMode, DimBrowserDriver, DimBrowserAction, DimToolClass, DimProvider, DimModelSlot, DimUsageState, DimBilling, DimCategory, DimInterrupt,
	}
	word := regexp.MustCompile(`^[a-z]+([._][a-z]+)*$`)
	for _, d := range dims {
		values := d.Values()
		assert.NotEmpty(t, values, d)
		assert.LessOrEqual(t, len(values), 32, "%s has too many values for a label", d)
		for _, v := range values {
			assert.Regexp(t, word, v, d)
		}
	}
	assert.Empty(t, DimCurrency.Values())
	assert.NotNil(t, DimCurrency.Values())
	assert.Nil(t, Dimension("run_id").Values())

	// The request estimate keeps the names the chat stream already uses.
	assert.Equal(t, []string{
		"images", "tool_schemas", "tool_arguments", "fresh_tool_results",
		"replayed_tool_results", "saved_tool_result_tokens",
	}, DimCategory.Values())
}

func TestCatalogAndBucketsAreCopies(t *testing.T) {
	t.Parallel()

	rows := Catalog()
	rows[1].Name = "changed"
	rows[1].Dimensions[0] = "changed"
	assert.Equal(t, "app_launches_ended_total", Catalog()[1].Name)
	assert.Equal(t, DimOutcome, Catalog()[1].Dimensions[0])

	buckets := DurationBuckets()
	require.True(t, slices.IsSorted(buckets))
	assert.Len(t, slices.Compact(slices.Clone(buckets)), len(buckets), "bounds are distinct")
	assert.Positive(t, buckets[0])
	buckets[0] = -1
	assert.Positive(t, DurationBuckets()[0])

	names := Names()
	names[0] = "changed"
	assert.Equal(t, NameLaunchStarted, Names()[0])
}

func TestSchemaVersion(t *testing.T) {
	t.Parallel()

	// Raising the version is a decision. Read the versioning rules in doc.go,
	// then change this number together with the consumers of the contract.
	assert.Equal(t, 1, SchemaVersion)
}
