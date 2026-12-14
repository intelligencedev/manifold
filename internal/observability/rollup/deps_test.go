package rollup

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"manifold/internal/signals/signalstest"
)

// The counting rules need the contract and the standard library, and nothing
// else: no logger, no tracer, no exporter, no database. That is also why
// capture and counting work with no exporter configured.
func TestRollupDependsOnTheContractOnly(t *testing.T) {
	t.Parallel()

	assert.ElementsMatch(t,
		[]string{"manifold/internal/signals", "manifold/internal/observability/rollup"},
		signalstest.Deps(t, "."))
}
