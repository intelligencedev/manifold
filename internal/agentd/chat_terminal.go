package agentd

import (
	"context"
	"errors"
	"sync"

	"manifold/internal/chatterminal"
)

// ChatTerminals is bound only in the local Wails window. No HTTP or agent tool
// exposes these shells. Paths always come from the session's project record.
type ChatTerminals struct {
	app      *app
	mu       sync.Mutex
	sessions map[terminalKey]*chatterminal.Session
	closed   bool
}

type terminalKey struct{ chat, project string }

func newChatTerminals(a *app) *ChatTerminals {
	return &ChatTerminals{app: a, sessions: make(map[terminalKey]*chatterminal.Session)}
}

// ChatTerminals provides the native window's user-operated terminal binding.
func (s *Server) ChatTerminals() *ChatTerminals { return s.app.chatTerminals }

func (t *ChatTerminals) Open(chat string, cols, rows int) (chatterminal.Info, error) {
	ctx := context.Background()
	a := t.app
	a.chatProjectMu.Lock()
	defer a.chatProjectMu.Unlock()
	sess, err := a.chatStore.GetSession(ctx, nil, chat)
	if err != nil {
		return chatterminal.Info{}, err
	}
	if sess.ProjectID == "" {
		sess, err = a.createTemporaryChatProject(ctx, nil, systemUserID, sess)
		if err != nil {
			return chatterminal.Info{}, err
		}
	}
	dir, err := a.projectsService.ContentRoot(ctx, systemUserID, sess.ProjectID)
	if err != nil {
		return chatterminal.Info{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return chatterminal.Info{}, errors.New("desktop is closing")
	}
	key := terminalKey{chat, sess.ProjectID}
	previous := t.sessions[key]
	if previous != nil && previous.Directory == dir {
		return previous.Info, nil
	}
	shell, err := chatterminal.Start(dir, cols, rows)
	if err != nil {
		return chatterminal.Info{}, err
	}
	if previous != nil {
		previous.Close()
	}
	t.sessions[key] = shell
	return shell.Info, nil
}

func (t *ChatTerminals) session(chat, id string) (*chatterminal.Session, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for key, s := range t.sessions {
		if key.chat == chat && s.ID == id {
			return s, nil
		}
	}
	return nil, errors.New("terminal has ended")
}

func (t *ChatTerminals) Read(chat, id string, offset int64) (chatterminal.Output, error) {
	s, err := t.session(chat, id)
	if err != nil {
		return chatterminal.Output{}, err
	}
	return s.Read(offset), nil
}
func (t *ChatTerminals) Write(chat, id, input string) error {
	s, err := t.session(chat, id)
	if err != nil {
		return err
	}
	return s.Write(input)
}
func (t *ChatTerminals) Resize(chat, id string, cols, rows int) error {
	s, err := t.session(chat, id)
	if err != nil {
		return err
	}
	return s.Resize(cols, rows)
}
func (t *ChatTerminals) End(chat, id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for key, s := range t.sessions {
		if key.chat == chat && s.ID == id {
			s.Close()
			delete(t.sessions, key)
			return
		}
	}
}
func (t *ChatTerminals) closeProject(chat, project string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for key, s := range t.sessions {
		if key.chat == chat && (project == "" || key.project == project) {
			s.Close()
			delete(t.sessions, key)
		}
	}
}
func (t *ChatTerminals) shutdown() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	for chat, s := range t.sessions {
		s.Close()
		delete(t.sessions, chat)
	}
}
