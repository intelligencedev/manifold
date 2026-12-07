package chatterminal

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

type replayProcess struct{ *bytes.Buffer }

func (replayProcess) Close() error          { return nil }
func (replayProcess) wait()                 {}
func (replayProcess) resize(int, int) error { return nil }

func TestScrollbackReplay(t *testing.T) {
	payload := bytes.Repeat([]byte("\x1b[1m test ✓ \x1b[0m\n"), 22000)
	s := Session{process: replayProcess{bytes.NewBuffer(payload)}, changed: make(chan struct{}), drained: make(chan struct{}), buffer: make([]byte, bufferSize)}
	s.collect()
	var cursor int64
	var recovered []byte
	for {
		output := s.Read(cursor)
		require.Equal(t, cursor == 0, output.Truncated)
		recovered = append(recovered, output.Data...)
		cursor = output.Next
		if output.Done {
			break
		}
	}
	require.Equal(t, payload[len(payload)-bufferSize:], recovered)
	require.EqualValues(t, len(payload), cursor)
}
