package llm

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBrowserVisionBudget(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 17, 33))))
	require.Equal(t, 32+2*3+4096, EstimateImageTokens([]GeneratedImage{{}, {Data: b.Bytes()}, {Data: []byte("invalid")}}))
	require.False(t, HasOverflowRecovery(t.Context()))
	require.True(t, HasOverflowRecovery(WithOverflowRecovery(t.Context())))
	require.False(t, IsContextOverflow(nil))
	require.False(t, IsContextOverflow(errors.New("timeout")))
	require.True(t, IsContextOverflow(errors.New("CONTEXT_LENGTH_EXCEEDED")))
}
