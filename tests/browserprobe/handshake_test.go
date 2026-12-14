package browserprobe

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const id = "00112233445566778899aabbccddeeff"

func TestHandshake(t *testing.T) {
	for _, mode := range []string{"valid", "stale", "expired", "cross-request"} {
		t.Run(mode, func(t *testing.T) {
			in, send := io.Pipe()
			out, reply := io.Pipe()
			defer send.Close()
			defer out.Close()
			now := time.Now()
			next := func() time.Time {
				n := now
				if mode == "expired" {
					now = now.Add(time.Minute)
				}
				return n
			}
			done := make(chan error, 1)
			go func() { defer reply.Close(); defer in.Close(); done <- Serve(origin, in, reply, next) }()
			require.NoError(t, writeFrame(send, message{1, "hello", id, ""}))
			m, err := readFrame(out)
			require.NoError(t, err)
			require.Equal(t, "challenge", m.Type)
			require.NotEmpty(t, m.Epoch)
			if mode == "stale" {
				m.Epoch = "old"
			}
			if mode == "cross-request" {
				m.RequestID = "11112233445566778899aabbccddeeff"
			}
			m.Type = "confirm"
			require.NoError(t, writeFrame(send, m))
			if mode == "valid" {
				got, err := readFrame(out)
				require.NoError(t, err)
				m.Type = "paired"
				require.Equal(t, m, got)
				require.NoError(t, <-done)
			} else {
				require.Error(t, <-done)
			}
		})
	}
}
func TestRejectFraming(t *testing.T) {
	require.Error(t, Serve("wrong", nil, nil, time.Now))
	for _, b := range [][]byte{nil, []byte("{}"), []byte(`{"v":1,"type":"hello","request_id":"00112233445566778899aabbccddeeff","cmd":"bad"}`), []byte("{}{}")} {
		var f bytes.Buffer
		require.NoError(t, binary.Write(&f, binary.NativeEndian, uint32(len(b))))
		f.Write(b)
		_, err := readFrame(&f)
		require.Error(t, err)
	}
	for _, n := range []uint32{maxFrame + 1, 5} {
		var f bytes.Buffer
		require.NoError(t, binary.Write(&f, binary.NativeEndian, n))
		_, err := readFrame(&f)
		require.Error(t, err)
	}
}
