package signals_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"manifold/internal/signals/signalstest"
)

// The contract is a leaf: it and its test helper depend on the standard
// library and on each other only. A producer that imports them gains nothing
// else. This is the O01 assertion in the form of a test, so it runs wherever
// the tests run.
func TestLeafDependsOnTheStandardLibraryOnly(t *testing.T) {
	t.Parallel()

	assert.Equal(t,
		[]string{"manifold/internal/signals"},
		signalstest.Deps(t, "manifold/internal/signals"))
	assert.ElementsMatch(t,
		[]string{"manifold/internal/signals", "manifold/internal/signals/signalstest"},
		signalstest.Deps(t, "manifold/internal/signals/signalstest"))
}
