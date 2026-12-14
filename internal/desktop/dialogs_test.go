package desktop

import (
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
