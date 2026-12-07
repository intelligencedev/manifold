// Package chatterminal hosts desktop user shells separately from agent tools.
package chatterminal

import (
	"errors"
	"io"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
)

type process interface {
	io.ReadWriteCloser
	resize(cols, rows int) error
	wait()
}

type Info struct {
	ID        string `json:"id"`
	Directory string `json:"directory"`
	Shell     string `json:"shell"`
}

type Output struct {
	Data      []byte `json:"data"`
	Next      int64  `json:"next"`
	More      bool   `json:"more"`
	Truncated bool   `json:"truncated"`
	Done      bool   `json:"done"`
}

type Session struct {
	Info
	process   process
	mu        sync.Mutex
	closeOnce sync.Once
	lifecycle sync.Mutex
	closed    bool
	done      bool
	buffer    []byte
	total     int64
	drained   chan struct{}
	changed   chan struct{}
}

const bufferSize = 256 * 1024

func Start(dir string, cols, rows int) (*Session, error) {
	if err := validateSize(cols, rows); err != nil {
		return nil, err
	}
	p, shell, err := startShell(dir, cols, rows)
	if err != nil {
		return nil, err
	}
	s := &Session{Info: Info{ID: uuid.NewString(), Directory: dir, Shell: filepath.Base(shell)}, process: p, changed: make(chan struct{}), drained: make(chan struct{}), buffer: make([]byte, bufferSize)}
	go s.collect()
	go func() {
		p.wait()
		// Let the reader consume the final write before releasing the PTY.
		select {
		case <-s.drained:
		case <-time.After(250 * time.Millisecond):
		}
		s.Close()
	}()
	return s, nil
}

func validateSize(cols, rows int) error {
	if cols < 1 || rows < 1 || cols > 4096 || rows > 4096 {
		return errors.New("invalid terminal dimensions")
	}
	return nil
}

func (s *Session) collect() {
	defer func() {
		s.mu.Lock()
		s.done = true
		close(s.changed)
		close(s.drained)
		s.mu.Unlock()
	}()
	buf := make([]byte, 16*1024)
	for {
		n, err := s.process.Read(buf)
		if n > 0 {
			s.mu.Lock()
			start := s.total % bufferSize
			copied := copy(s.buffer[start:], buf[:n])
			copy(s.buffer, buf[copied:n])
			s.total += int64(n)
			close(s.changed)
			s.changed = make(chan struct{})
			s.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// Read waits for bytes or an exit and supports resuming from a byte offset.
func (s *Session) Read(after int64) Output {
	s.mu.Lock()
	if after == s.total && !s.done {
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-time.After(time.Second):
		}
		s.mu.Lock()
	}
	defer s.mu.Unlock()
	oldest := max(int64(0), s.total-bufferSize)
	truncated := after < oldest || after > s.total
	if truncated {
		after = oldest
	}
	next := min(s.total, after+32*1024)
	var data []byte
	if next > after {
		data = make([]byte, next-after)
		copied := copy(data, s.buffer[after%bufferSize:])
		copy(data[copied:], s.buffer)
	}
	return Output{Data: data, Next: next, Truncated: truncated, More: next < s.total, Done: s.done && next == s.total}
}
func (s *Session) Write(input string) error { _, err := io.WriteString(s.process, input); return err }
func (s *Session) Resize(cols, rows int) error {
	if err := validateSize(cols, rows); err != nil {
		return err
	}
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.closed {
		return nil
	}
	return s.process.resize(cols, rows)
}
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		s.lifecycle.Lock()
		defer s.lifecycle.Unlock()
		s.closed = true
		_ = s.process.Close()
	})
}
