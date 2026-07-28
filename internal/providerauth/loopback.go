package providerauth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ErrCallbackPortBusy reports that no registered OAuth callback port is available.
var ErrCallbackPortBusy = errors.New("provider OAuth callback port is busy")

// LoginFlow is one in-progress browser login. Its unexported fields own the
// ephemeral loopback server and are never exposed to API callers.
type LoginFlow struct {
	ID          string    `json:"id"`
	Provider    string    `json:"provider"`
	AuthURL     string    `json:"auth_url"`
	RedirectURI string    `json:"redirect_uri"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type loginFlow struct {
	LoginFlow
	descriptor Descriptor
	pkce       PKCE
	state      string
	listener   net.Listener
	server     *http.Server
	cancel     context.CancelFunc
	mu         sync.RWMutex
	stateValue LoginState
}

type LoginState struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Status Status `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
}

// StartLogin binds the callback listener and creates a pending login flow.
func (m *Manager) StartLogin(ctx context.Context, provider string) (*LoginFlow, error) {
	descriptor, ok := Lookup(provider)
	if !ok {
		return nil, fmt.Errorf("provider %q does not support account sign-in", provider)
	}
	listener, port, err := bindCallbackPort(descriptor)
	if err != nil {
		return nil, err
	}
	pkce, err := NewPKCE()
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	state, err := NewState()
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	flowID, err := NewState()
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	redirectURI := fmt.Sprintf("http://localhost:%d%s", port, descriptor.CallbackPath)
	authURL := buildAuthorizeURL(descriptor, redirectURI, pkce.Challenge, state)
	flowCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	flow := &loginFlow{
		LoginFlow:  LoginFlow{ID: flowID, Provider: descriptor.Provider, AuthURL: authURL, RedirectURI: redirectURI, ExpiresAt: time.Now().Add(5 * time.Minute)},
		descriptor: descriptor,
		pkce:       pkce,
		state:      state,
		listener:   listener,
		cancel:     cancel,
		stateValue: LoginState{ID: flowID, State: "pending"},
	}
	flow.server = &http.Server{Handler: m.loopbackHandler(flow)}

	m.mu.Lock()
	for _, existing := range m.flows {
		if existing.Provider == descriptor.Provider {
			m.stopFlowLocked(existing, "error", "sign-in was replaced by a newer attempt")
		}
	}
	m.flows[flowID] = flow
	m.mu.Unlock()
	go func() { _ = flow.server.Serve(listener) }()
	go func() {
		<-flowCtx.Done()
		if errors.Is(flowCtx.Err(), context.DeadlineExceeded) {
			m.finishFlow(flow, "expired", "sign-in timed out")
		}
	}()
	return &flow.LoginFlow, nil
}

func bindCallbackPort(descriptor Descriptor) (net.Listener, int, error) {
	var failures []error
	for _, port := range descriptor.CallbackPorts {
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err == nil {
			return listener, port, nil
		}
		failures = append(failures, err)
	}
	for _, err := range failures {
		if errors.Is(err, syscall.EADDRINUSE) || strings.Contains(strings.ToLower(err.Error()), "address already in use") {
			ports := make([]string, 0, len(descriptor.CallbackPorts))
			for _, port := range descriptor.CallbackPorts {
				ports = append(ports, strconv.Itoa(port))
			}
			return nil, 0, fmt.Errorf("%w: ports %s are in use — quit the Codex CLI (or another app holding them) and try again", ErrCallbackPortBusy, strings.Join(ports, " and "))
		}
	}
	return nil, 0, fmt.Errorf("bind provider OAuth callback listener: %w", errors.Join(failures...))
}

func buildAuthorizeURL(descriptor Descriptor, redirectURI, challenge, state string) string {
	query := url.Values{"response_type": {"code"}, "client_id": {descriptor.ClientID}, "redirect_uri": {redirectURI}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}, "state": {state}}
	if descriptor.Scope != "" {
		query.Set("scope", descriptor.Scope)
	}
	if descriptor.AuthorizeParams != nil {
		for key, value := range descriptor.AuthorizeParams() {
			query.Set(key, value)
		}
	}
	return descriptor.AuthorizeURL + "?" + query.Encode()
}

func (m *Manager) loopbackHandler(flow *loginFlow) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != flow.descriptor.CallbackPath {
			if r.URL.Path == "/favicon.ico" {
				http.NotFound(w, r)
				return
			}
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("state") != flow.state || flow.state == "" {
			writeLoopbackPage(w, http.StatusBadRequest, "Sign-in could not be completed", "The login state did not match. Return to Manifold and try again.")
			return
		}
		if providerErr := r.URL.Query().Get("error"); providerErr != "" {
			message := providerErr
			if detail := r.URL.Query().Get("error_description"); detail != "" {
				message += ": " + detail
			}
			writeLoopbackPage(w, http.StatusBadRequest, "Sign-in could not be completed", message)
			go m.finishFlow(flow, "error", message)
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			writeLoopbackPage(w, http.StatusBadRequest, "Sign-in could not be completed", "The provider did not return an authorization code.")
			return
		}
		cred, err := flow.descriptor.Exchange(r.Context(), http.DefaultClient, code, flow.pkce.Verifier, flow.RedirectURI, flow.state)
		if err != nil {
			writeLoopbackPage(w, http.StatusBadRequest, "Sign-in could not be completed", "Token exchange failed. Return to Manifold and try again.")
			go m.finishFlow(flow, "error", err.Error())
			return
		}
		if err := m.store.SaveCredential(flow.Provider, cred); err != nil {
			writeLoopbackPage(w, http.StatusInternalServerError, "Sign-in could not be completed", "Manifold could not store the credential. Return to Manifold and try again.")
			go m.finishFlow(flow, "error", err.Error())
			return
		}
		m.Invalidate(flow.Provider)
		writeLoopbackPage(w, http.StatusOK, "You’re signed in", "Return to Manifold.")
		go m.finishFlow(flow, "complete", "")
	})
}

func writeLoopbackPage(w http.ResponseWriter, status int, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<!doctype html><html><head><title>%s</title></head><body><h1>%s</h1><p>%s</p></body></html>", title, title, message)
}

// LoginStatus returns a poll-friendly snapshot of a login flow.
func (m *Manager) LoginStatus(id string) (LoginState, error) {
	m.mu.Lock()
	flow := m.flows[id]
	m.mu.Unlock()
	if flow == nil {
		return LoginState{}, fmt.Errorf("provider OAuth login flow not found")
	}
	flow.mu.RLock()
	state := flow.stateValue
	flow.mu.RUnlock()
	return state, nil
}

// CancelLogin tears down a pending login flow.
func (m *Manager) CancelLogin(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	flow := m.flows[id]
	if flow == nil {
		return fmt.Errorf("provider OAuth login flow not found")
	}
	flow.mu.RLock()
	pending := flow.stateValue.State == "pending"
	flow.mu.RUnlock()
	if pending {
		m.stopFlowLocked(flow, "error", "sign-in cancelled")
	}
	return nil
}

func (m *Manager) finishFlow(flow *loginFlow, state, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopFlowLocked(flow, state, message)
}

func (m *Manager) stopFlowLocked(flow *loginFlow, state, message string) {
	flow.mu.Lock()
	if flow.stateValue.State != "pending" {
		flow.mu.Unlock()
		return
	}
	flow.stateValue.State = state
	flow.stateValue.Error = message
	flow.mu.Unlock()
	if state == "complete" {
		status, err := m.Status(flow.Provider)
		if err == nil {
			flow.mu.Lock()
			flow.stateValue.Status = status
			flow.mu.Unlock()
		}
	}
	if flow.cancel != nil {
		flow.cancel()
	}
	if flow.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		go func() {
			defer cancel()
			_ = flow.server.Shutdown(ctx)
		}()
	}
}
