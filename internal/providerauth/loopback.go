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
	"syscall"
	"time"

	"manifold/internal/credentials"
)

// ErrCallbackPortBusy reports that no registered OAuth callback port is available.
var ErrCallbackPortBusy = errors.New("provider OAuth callback port is busy")

// LoginFlow is the public snapshot of an in-progress browser login.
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
	ctx        context.Context
	exchanging bool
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A provider can have a single registered port. Release the previous
	// listener before trying to bind it again, even on a rapid retry.
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, old := range m.flows {
		if old.Provider == descriptor.Provider {
			m.stopFlowLocked(old, "error", "sign-in was replaced by a newer attempt")
			delete(m.flows, id)
		}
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
	flow.ctx = flowCtx
	flow.server = &http.Server{
		Handler:           m.loopbackHandler(flow),
		BaseContext:       func(net.Listener) context.Context { return flowCtx },
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       10 * time.Second,
	}
	m.flows[flowID] = flow
	go func() {
		if err := flow.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			m.finishFlow(flow, "error", "sign-in listener stopped")
		}
	}()
	go func() {
		<-flowCtx.Done()
		if errors.Is(flowCtx.Err(), context.DeadlineExceeded) {
			m.finishFlow(flow, "expired", "sign-in timed out")
		} else {
			m.finishFlow(flow, "error", "sign-in cancelled")
		}
	}()
	snapshot := flow.LoginFlow
	return &snapshot, nil
}

func bindCallbackPort(descriptor Descriptor) (net.Listener, int, error) {
	var failures []error
	for _, port := range descriptor.CallbackPorts {
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err == nil {
			return listener, listener.Addr().(*net.TCPAddr).Port, nil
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
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		const failed = "Sign-in could not be completed"
		q := r.URL.Query()
		if q.Get("state") != flow.state || flow.state == "" {
			writeLoopbackPage(w, http.StatusBadRequest, failed, "The login state did not match. Return to Manifold and try again.")
			return
		}
		code := q.Get("code")
		if code == "" && q.Get("error") == "" {
			writeLoopbackPage(w, http.StatusBadRequest, failed, "The provider did not return an authorization code.")
			return
		}
		if !m.claimCallback(flow) {
			writeLoopbackPage(w, http.StatusConflict, failed, "This sign-in is no longer available.")
			return
		}
		if q.Get("error") != "" {
			const message = "The provider did not authorize sign-in. Return to Manifold and try again."
			m.finishFlow(flow, "error", message)
			writeLoopbackPage(w, http.StatusBadRequest, failed, message)
			return
		}
		cred, err := flow.descriptor.Exchange(r.Context(), http.DefaultClient, code, flow.pkce.Verifier, flow.RedirectURI, flow.state)
		if err != nil {
			const message = "Token exchange failed. Return to Manifold and try again."
			m.finishFlow(flow, "error", message)
			writeLoopbackPage(w, http.StatusBadRequest, failed, message)
			return
		}
		if !m.commitLogin(flow, cred) {
			writeLoopbackPage(w, http.StatusConflict, failed, "This sign-in could not be saved. Return to Manifold and try again.")
			return
		}
		writeLoopbackPage(w, http.StatusOK, "You’re signed in", "Return to Manifold.")
	})
}

// A callback can claim a pending flow only once. Never hold the manager
// lock across a network exchange. Cancel and retry must still work.
func (m *Manager) claimCallback(flow *loginFlow) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if flow.exchanging || !m.pendingLocked(flow) {
		return false
	}
	flow.exchanging = true
	return true
}

func (m *Manager) pendingLocked(flow *loginFlow) bool {
	return m.flows[flow.ID] == flow && flow.stateValue.State == "pending" && flow.ctx.Err() == nil
}

func (m *Manager) commitLogin(flow *loginFlow, cred credentials.Credential) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.pendingLocked(flow) {
		return false
	}
	if err := m.store.SaveCredential(flow.Provider, cred); err != nil {
		m.stopFlowLocked(flow, "error", "Could not save the account. Check credential storage and try again.")
		return false
	}
	if source := m.sources[flow.Provider]; source != nil {
		source.Invalidate()
	}
	m.stopFlowLocked(flow, "complete", "")
	return true
}

func writeLoopbackPage(w http.ResponseWriter, status int, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<!doctype html><html><head><title>%s</title></head><body><h1>%s</h1><p>%s</p></body></html>", title, title, message)
}

// LoginStatus returns a poll-friendly snapshot of a login flow.
func (m *Manager) LoginStatus(id string) (LoginState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if flow := m.flows[id]; flow != nil {
		return flow.stateValue, nil
	}
	return LoginState{}, fmt.Errorf("provider OAuth login flow not found")
}

// CancelLogin tears down a pending login flow.
func (m *Manager) CancelLogin(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	flow := m.flows[id]
	if flow == nil {
		return fmt.Errorf("provider OAuth login flow not found")
	}
	m.stopFlowLocked(flow, "error", "sign-in cancelled")
	return nil
}

func (m *Manager) finishFlow(flow *loginFlow, state, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopFlowLocked(flow, state, message)
}

func (m *Manager) stopFlowLocked(flow *loginFlow, state, message string) {
	if flow.stateValue.State != "pending" {
		return
	}
	flow.stateValue.State = state
	flow.stateValue.Error = message
	if state == "complete" {
		if status, err := m.Status(flow.Provider); err == nil {
			flow.stateValue.Status = status
		}
	}
	flow.cancel()
	_ = flow.listener.Close()
	// Let the active handler finish its page before closing its connection.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := flow.server.Shutdown(ctx); err != nil {
			_ = flow.server.Close()
		}
	}()
}
