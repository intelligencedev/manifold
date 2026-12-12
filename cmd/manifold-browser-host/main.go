// Command manifold-browser-host is an M1 transport probe. It cannot execute
// commands, open a browser or receive page data. One handshake per native port.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

const origin = "chrome-extension://dgajlmfhiihknljnflknelllfcphlgpn/"
const maxFrame = 256 << 10

type message struct {
	V         int    `json:"v"`
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Epoch     string `json:"epoch,omitempty"`
}

func readFrame(r io.Reader) (message, error) {
	var m message
	var n uint32
	if err := binary.Read(r, binary.NativeEndian, &n); err != nil {
		return m, err
	}
	if n == 0 || n > maxFrame {
		return m, errors.New("invalid frame length")
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return m, err
	}
	d := json.NewDecoder(bytes.NewReader(buf))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil || d.Decode(new(any)) != io.EOF {
		return m, errors.New("invalid envelope")
	}
	if m.V != 1 || len(m.RequestID) != 32 {
		return m, errors.New("invalid request")
	}
	if _, err := hex.DecodeString(m.RequestID); err != nil {
		return m, errors.New("invalid request ID")
	}
	return m, nil
}
func writeFrame(w io.Writer, m message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) > maxFrame {
		return errors.New("oversized response")
	}
	if err = binary.Write(w, binary.NativeEndian, uint32(len(b))); err != nil {
		return err
	}
	n, err := w.Write(b)
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return err
}
func serve(caller string, r io.Reader, w io.Writer, now func() time.Time) error {
	if caller != origin {
		return errors.New("unexpected caller")
	}
	hello, err := readFrame(r)
	if err != nil {
		return err
	}
	if hello.Type != "hello" || hello.Epoch != "" {
		return errors.New("expected fresh hello")
	}
	challenge := message{1, "challenge", hello.RequestID, rand.Text()}
	expires := now().Add(time.Minute)
	if err = writeFrame(w, challenge); err != nil {
		return err
	}
	answer, err := readFrame(r)
	if err != nil {
		return err
	}
	challenge.Type = "confirm"
	if answer != challenge || !now().Before(expires) {
		return errors.New("unmatched or expired challenge")
	}
	// Echo only a transport receipt. This confers no site grant or agent authority.
	challenge.Type = "paired"
	return writeFrame(w, challenge)
}
func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	timeout := time.AfterFunc(65*time.Second, func() { os.Exit(1) })
	defer timeout.Stop()
	if err := serve(os.Args[1], os.Stdin, os.Stdout, time.Now); err != nil {
		fmt.Fprintln(os.Stderr, "browser probe refused")
		os.Exit(1)
	}
}
