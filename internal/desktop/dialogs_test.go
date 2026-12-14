package desktop

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsDialogCancelled(t *testing.T) {
	t.Parallel()
	assert.True(t, isDialogCancelled(errors.New("cancelled by user")))
	assert.False(t, isDialogCancelled(nil))
	assert.False(t, isDialogCancelled(fmt.Errorf("open dialog: access denied")))
}

func TestChooseLegacySettingsRequiresWindowHost(t *testing.T) {
	t.Parallel()
	path, err := ChooseLegacySettings(nil)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, path)
}

func TestAbandonedQuestionNeverOpens(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.Empty(t, Ask(ctx, nil, "Question", "Proceed?", "OK", "Cancel"))
	assert.False(t, confirm(ctx, nil, "Question", "Proceed?", "OK"))
}
