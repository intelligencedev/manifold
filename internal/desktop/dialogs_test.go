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

func TestFileSelectionNeverUsesAPathAfterFailure(t *testing.T) {
	t.Parallel()
	denied := errors.New("permission denied")
	for _, tc := range []struct {
		path    string
		err     error
		want    string
		wantErr error
	}{
		{"chosen", nil, "chosen", nil}, {"", nil, "", nil}, {"stale", errors.New(dialogCancelled), "", nil}, {"stale", denied, "", denied},
	} {
		path, err := selection(tc.path, tc.err)
		assert.Equal(t, tc.want, path)
		assert.ErrorIs(t, err, tc.wantErr)
	}
}
