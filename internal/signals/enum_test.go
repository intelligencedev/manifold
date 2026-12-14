package signals

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnumsAcceptTheirValuesAndNothingElse(t *testing.T) {
	t.Parallel()

	for _, v := range outcomes {
		assert.True(t, v.Valid(), v)
	}
	for _, v := range operations {
		assert.True(t, v.Valid(), v)
	}
	for _, v := range launchPhases {
		assert.True(t, v.Valid(), v)
	}
	for _, v := range setupSteps {
		assert.True(t, v.Valid(), v)
	}
	for _, v := range runStates {
		assert.True(t, v.Valid(), v)
	}
	for _, v := range responseModes {
		assert.True(t, v.Valid(), v)
	}
	for _, v := range providerFamilies {
		assert.True(t, v.Valid(), v)
	}
	for _, v := range modelSlots {
		assert.True(t, v.Valid(), v)
	}
	for _, v := range billings {
		assert.True(t, v.Valid(), v)
	}
	for _, v := range usageStates {
		assert.True(t, v.Valid(), v)
	}

	assert.False(t, Outcome("").Valid())
	assert.False(t, Outcome("Success").Valid())
	assert.False(t, Operation("").Valid())
	assert.False(t, LaunchPhase("boot").Valid())
	assert.False(t, SetupStep("").Valid())
	assert.False(t, RunState("done").Valid())
	assert.False(t, ResponseMode("").Valid())
	assert.False(t, ProviderFamily("acme").Valid())
	assert.False(t, ModelSlot("gpt").Valid())
	assert.False(t, Billing("free").Valid())
	assert.False(t, UsageState("").Valid())
}

func TestOnlyChatIsARun(t *testing.T) {
	t.Parallel()

	assert.True(t, OperationChat.IsRun())
	assert.False(t, OperationLaunch.IsRun())
	assert.False(t, OperationSetup.IsRun())
	assert.False(t, Operation("").IsRun())
}

func TestWaitingStates(t *testing.T) {
	t.Parallel()

	assert.True(t, RunQueued.Waiting())
	assert.True(t, RunWaitingHuman.Waiting())
	assert.False(t, RunExecuting.Waiting())
}

// Every error code leads to a fixed action in the app. An action is a short
// word; it can never be a link or a command.
func TestEveryErrorCodeHasAFixedRecoveryAction(t *testing.T) {
	t.Parallel()

	word := regexp.MustCompile(`^[a-z]+(_[a-z]+)*$`)
	seen := map[ErrorCode]bool{}
	for _, row := range errorCodes {
		require.False(t, seen[row.code], "duplicate code %s", row.code)
		seen[row.code] = true

		assert.Regexp(t, word, string(row.code))
		assert.True(t, row.code.Valid())
		assert.Equal(t, row.action, row.code.RecoveryAction())
		assert.Regexp(t, word, string(row.action), "action of %s", row.code)
	}

	assert.False(t, ErrorCode("").Valid())
	assert.False(t, ErrorCode("https://example.invalid/help").Valid())
	assert.Empty(t, ErrorCode("").RecoveryAction())
	assert.Empty(t, ErrorCode("made_up").RecoveryAction())
	assert.Equal(t, RecoverOpenModelSettings, ErrProviderTimeout.RecoveryAction())
}
