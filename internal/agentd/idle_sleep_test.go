package agentd

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIdleSleepGuardHoldsOnlyWhileRunsExecute(t *testing.T) {
	t.Parallel()
	var held, released int
	guard := &idleSleepGuard{active: map[string]struct{}{}, holding: func() (func(), error) {
		held++
		return func() { released++ }, nil
	}}
	guard.track("a", true)
	guard.track("b", true)
	guard.track("a", true)
	assert.Equal(t, 1, held, "one assertion covers every executing run")
	guard.track("a", false)
	assert.Zero(t, released)
	guard.track("b", false)
	assert.Equal(t, 1, released, "a waiting, paused or finished run must let the computer sleep")
	guard.track("c", true)
	guard.close()
	assert.Equal(t, 2, held)
	assert.Equal(t, 2, released)

	failing := &idleSleepGuard{active: map[string]struct{}{}, holding: func() (func(), error) { return nil, errors.New("no caffeinate") }}
	failing.track("a", true)
	failing.track("a", false)

	var off *idleSleepGuard
	off.track("a", true)
	off.close()
	assert.Nil(t, newIdleSleepGuard(false))
}
