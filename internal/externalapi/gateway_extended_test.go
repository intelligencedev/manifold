package externalapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"manifold/internal/agent/inputrequest"
	"manifold/internal/control"
	"manifold/internal/externalaccess"
	"manifold/internal/observability"
	"manifold/internal/signals"
)

type fakeExtendedBackend struct {
	fakeControlBackend

	extMu          sync.Mutex
	runs           map[string]control.RunSummary
	cancelledRuns  map[string]bool
	answeredInputs map[string]string
	files          map[string]string // key: projectID + ":" + path
	secrets        map[string]string
	mcpServers     map[string]control.MCPServerMetadata
	decisionCalls  int
	relaunchCalls  int
}

func newFakeExtendedBackend() *fakeExtendedBackend {
	return &fakeExtendedBackend{
		fakeControlBackend: fakeControlBackend{
			revision: 3,
			rules: []observability.PriceRule{
				{Provider: signals.ProviderOpenAI, Model: "gpt-4o", From: "2026-01-01", Currency: "USD", Input: floatPtr(2.5), Output: floatPtr(10.0)},
			},
			agents: []control.AgentDetail{
				{Name: "researcher", Description: "Research helper", Provider: "openai", Model: "gpt-4o", EnableTools: true},
				{Name: "coder", Description: "Code helper", Provider: "openai", Model: "gpt-4o", EnableTools: true},
			},
			projects: []control.ProjectSummary{
				{ID: "proj-1", Name: "Alpha", Mounted: true, UpdatedAt: time.Now().UTC()},
			},
		},
		runs:           make(map[string]control.RunSummary),
		cancelledRuns:  make(map[string]bool),
		answeredInputs: make(map[string]string),
		files: map[string]string{
			"proj-1:README.md": "current content",
		},
		secrets:    make(map[string]string),
		mcpServers: make(map[string]control.MCPServerMetadata),
	}
}

func (f *fakeExtendedBackend) StartRun(_ context.Context, grant control.ExecutionGrant, in control.StartRunInput) (control.RunSummary, error) {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	id := "run-" + in.IdempotencyKey
	sessID := in.SessionID
	if sessID == "" {
		sessID = "sess-" + grant.PrincipalID + "-" + in.IdempotencyKey
	}
	res := control.RunSummary{
		RunID:      id,
		SessionID:  sessID,
		ProjectID:  in.ProjectID,
		TargetType: in.TargetType,
		TargetName: in.TargetName,
		Status:     "running",
		CreatedAt:  time.Now().UTC(),
	}
	f.runs[id] = res
	return res, nil
}

func (f *fakeExtendedBackend) GetRun(_ context.Context, runID string) (control.RunSummary, error) {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	r, ok := f.runs[runID]
	if !ok {
		return control.RunSummary{}, control.NewError(control.CodeNotFound, "run not found", nil)
	}
	return r, nil
}

func (f *fakeExtendedBackend) ListRunEvents(_ context.Context, runID string, afterSeq int64, _ int) (control.RunEventPage, error) {
	return control.RunEventPage{
		RunID: runID,
		Events: []control.RunEvent{
			{Sequence: afterSeq + 1, Type: "status", Summary: "running", CreatedAt: time.Now().UTC()},
		},
		NextSequence: afterSeq + 1,
	}, nil
}

func (f *fakeExtendedBackend) CancelRun(_ context.Context, runID string) error {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	f.cancelledRuns[runID] = true
	if r, ok := f.runs[runID]; ok {
		r.Status = "cancelled"
		f.runs[runID] = r
	}
	return nil
}

func (f *fakeExtendedBackend) AnswerClarification(_ context.Context, _ string, requestID, answer string, _ []string) error {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	f.answeredInputs[requestID] = answer
	return nil
}

func (f *fakeExtendedBackend) ListSessions(_ context.Context, ids []string) ([]control.SessionSummary, error) {
	out := make([]control.SessionSummary, 0, len(ids))
	for _, id := range ids {
		out = append(out, control.SessionSummary{ID: id, Name: "Session " + id, UpdatedAt: time.Now().UTC()})
	}
	return out, nil
}

func (f *fakeExtendedBackend) GetMessages(_ context.Context, sessionID string, _ int) ([]control.SessionMessage, error) {
	return []control.SessionMessage{{ID: "m1", Role: "user", Content: "hi from " + sessionID, CreatedAt: time.Now().UTC()}}, nil
}

func (f *fakeExtendedBackend) ListTree(_ context.Context, _ string, _ string) ([]control.ProjectFileEntry, error) {
	return []control.ProjectFileEntry{{Path: "README.md", Name: "README.md", Type: "file", Size: 15}}, nil
}

func (f *fakeExtendedBackend) ReadFile(_ context.Context, projectID, relPath string) (control.ProjectFileContent, error) {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	content, ok := f.files[projectID+":"+relPath]
	if !ok {
		return control.ProjectFileContent{}, control.NewError(control.CodeNotFound, "not found", nil)
	}
	sum := sha256.Sum256([]byte(content))
	return control.ProjectFileContent{
		ProjectID: projectID,
		Path:      relPath,
		Content:   content,
		SHA256:    hex.EncodeToString(sum[:]),
	}, nil
}

func (f *fakeExtendedBackend) MountProject(_ context.Context, name, _ string) (control.ProjectSummary, error) {
	return control.ProjectSummary{ID: "proj-mounted", Name: name, Mounted: true, UpdatedAt: time.Now().UTC()}, nil
}

func (f *fakeExtendedBackend) UndoFileChange(_ context.Context, in control.FileUndoInput) (control.FileUndoResult, error) {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	key := in.ProjectID + ":" + in.Path
	cur, ok := f.files[key]
	if !ok {
		return control.FileUndoResult{}, control.NewError(control.CodeNotFound, "not found", nil)
	}
	curSum := sha256.Sum256([]byte(cur))
	if !strings.EqualFold(hex.EncodeToString(curSum[:]), in.ExpectedSHA256) {
		return control.FileUndoResult{}, control.NewError(control.CodeRevisionConflict, "file changed", nil)
	}
	f.files[key] = in.RestoreContent
	newSum := sha256.Sum256([]byte(in.RestoreContent))
	return control.FileUndoResult{
		ProjectID: in.ProjectID,
		Path:      in.Path,
		NewSHA256: hex.EncodeToString(newSum[:]),
		Restored:  true,
	}, nil
}

func (f *fakeExtendedBackend) ListSecrets(_ context.Context) ([]control.SecretMetadata, error) {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	out := make([]control.SecretMetadata, 0, len(f.secrets))
	for name := range f.secrets {
		out = append(out, control.SecretMetadata{Name: name, HasValue: true})
	}
	return out, nil
}

func (f *fakeExtendedBackend) UpsertSecret(_ context.Context, in control.SecretUpsertInput) (control.SecretMetadata, error) {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	f.secrets[in.Name] = in.Value
	return control.SecretMetadata{Name: in.Name, Description: in.Description, HasValue: true}, nil
}

func (f *fakeExtendedBackend) DeleteSecret(_ context.Context, name string) error {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	delete(f.secrets, name)
	return nil
}

func (f *fakeExtendedBackend) ListServers(_ context.Context) ([]control.MCPServerMetadata, error) {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	out := make([]control.MCPServerMetadata, 0, len(f.mcpServers))
	for _, s := range f.mcpServers {
		out = append(out, s)
	}
	return out, nil
}

func (f *fakeExtendedBackend) UpsertServer(_ context.Context, in control.MCPServerUpsertInput) (control.MCPServerMetadata, error) {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	meta := control.MCPServerMetadata{Name: in.Name, Transport: "http", URL: in.URL, Command: in.Command, Disabled: in.Disabled}
	f.mcpServers[in.Name] = meta
	return meta, nil
}

func (f *fakeExtendedBackend) DeleteServer(_ context.Context, name string) error {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	delete(f.mcpServers, name)
	return nil
}

func (f *fakeExtendedBackend) Defaults(_ context.Context) (map[string]any, error) {
	return map[string]any{"presets": []any{}}, nil
}

func (f *fakeExtendedBackend) RunDecision(_ context.Context, _ control.DecisionRunInput) (control.DecisionRunResult, error) {
	f.extMu.Lock()
	defer f.extMu.Unlock()
	f.decisionCalls++
	return control.DecisionRunResult{Status: 200, Body: json.RawMessage(`{"choice":"A"}`)}, nil
}

func (f *fakeExtendedBackend) Snapshot(_ context.Context) (control.ObservabilitySnapshot, error) {
	return control.ObservabilitySnapshot{ActiveDBGeneration: "manifold.db", AgentCount: 2, ProjectCount: 1}, nil
}

func (f *fakeExtendedBackend) State(_ context.Context) (control.ComputerUseRuntimeState, error) {
	return control.ComputerUseRuntimeState{Enabled: false, DesktopOnlyNote: "desktop-only"}, nil
}

func newExtendedTestGateway(t *testing.T) (*Gateway, *externalaccess.Store, *fakeExtendedBackend) {
	t.Helper()
	ctx := t.Context()
	store, err := externalaccess.OpenStore(ctx, filepath.Join(t.TempDir(), externalaccess.StoreFilename))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.UpdateConfig(ctx, true, false, 41900, "manifold.db")
	require.NoError(t, err)

	backend := newFakeExtendedBackend()
	svc := control.NewService(control.Dependencies{
		Status:   backend,
		Agents:   backend,
		Projects: backend,
		Pricing:  backend,
		Extended: control.ExtendedDependencies{
			Runs:          backend,
			Sessions:      backend,
			ProjectFiles:  backend,
			Secrets:       backend,
			MCPServers:    backend,
			Decisions:     backend,
			Observability: backend,
			ComputerUse:   backend,
			Relaunch: func(context.Context) error {
				backend.extMu.Lock()
				backend.relaunchCalls++
				backend.extMu.Unlock()
				return nil
			},
		},
	})
	gw := NewGateway(svc, store)
	gw.authority = "127.0.0.1:41900"
	return gw, store, backend
}

func doExternalJSON(t *testing.T, handler http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:41900"+path, &buf)
	req.Host = "127.0.0.1:41900"
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestExtendedRunIsolationClarificationsAndRevocation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	gw, store, backend := newExtendedTestGateway(t)
	handler := gw.Handler()

	tokA, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "Runner A",
		Preset: externalaccess.PresetAgentRunner,
	})
	require.NoError(t, err)

	tokB, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "Runner B",
		Preset: externalaccess.PresetAgentRunner,
	})
	require.NoError(t, err)

	// Start run as Token A.
	rec := doExternalJSON(t, handler, http.MethodPost, "/api/v1/runs", tokA.Token, map[string]any{
		"target_type":     "agent",
		"target_name":     "coder",
		"project_id":      "proj-1",
		"prompt":          "check tests",
		"idempotency_key": "idem-run-1",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var started control.RunSummary
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &started))
	require.Equal(t, "run-idem-run-1", started.RunID)

	// Token B cannot inspect, stream events, cancel, or read Token A's run or session.
	require.Equal(t, http.StatusNotFound, doExternalJSON(t, handler, http.MethodGet, "/api/v1/runs/"+started.RunID, tokB.Token, nil).Code)
	require.Equal(t, http.StatusNotFound, doExternalJSON(t, handler, http.MethodGet, "/api/v1/runs/"+started.RunID+"/events", tokB.Token, nil).Code)
	require.Equal(t, http.StatusNotFound, doExternalJSON(t, handler, http.MethodPost, "/api/v1/runs/"+started.RunID+"/cancel", tokB.Token, nil).Code)
	require.Equal(t, http.StatusNotFound, doExternalJSON(t, handler, http.MethodGet, "/api/v1/sessions/"+started.SessionID+"/messages", tokB.Token, nil).Code)

	// Register one clarification and one command approval input request on Token A's run.
	require.NoError(t, store.RegisterInputRequest(ctx, externalaccess.PendingInputRecord{
		RequestID:   "clarify-1",
		RunID:       started.RunID,
		PrincipalID: tokA.Principal.ID,
		Kind:        inputrequest.KindClarification,
	}))
	require.NoError(t, store.RegisterInputRequest(ctx, externalaccess.PendingInputRecord{
		RequestID:   "approve-cmd-1",
		RunID:       started.RunID,
		PrincipalID: tokA.Principal.ID,
		Kind:        inputrequest.KindHumanApproval,
	}))

	// Security approval MUST be denied externally with 403.
	rec = doExternalJSON(t, handler, http.MethodPost, "/api/v1/runs/"+started.RunID+"/clarifications/approve-cmd-1", tokA.Token, map[string]any{
		"answer": "approve",
	})
	require.Equal(t, http.StatusForbidden, rec.Code)

	// Clarification succeeds for owner Token A.
	rec = doExternalJSON(t, handler, http.MethodPost, "/api/v1/runs/"+started.RunID+"/clarifications/clarify-1", tokA.Token, map[string]any{
		"answer": "use Go 1.27",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "use Go 1.27", backend.answeredInputs["clarify-1"])

	// Revoking Token A cancels its active run immediately.
	require.NoError(t, gw.RevokePrincipal(ctx, tokA.Principal.ID))
	require.True(t, backend.cancelledRuns[started.RunID])
}

func TestExtendedApprovalsSecretBindingRecursionAndGuardedUndo(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	gw, store, backend := newExtendedTestGateway(t)
	handler := gw.Handler()

	fullTok, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "Full Automation",
		Preset: externalaccess.PresetFullAutomation,
	})
	require.NoError(t, err)

	// 1. Secret upsert is approval-gated and never leaks plaintext secret value.
	const secretPlaintext = "sk-super-secret-value-never-leak"
	rec := doExternalJSON(t, handler, http.MethodPut, "/api/v1/secrets", fullTok.Token, map[string]any{
		"name":        "OPENAI_DECISIONS",
		"description": "OpenAI decisions key",
		"value":       secretPlaintext,
	})
	require.Equal(t, http.StatusAccepted, rec.Code)
	require.NotContains(t, rec.Body.String(), secretPlaintext)

	var secretReceipt ApprovalRequiredResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &secretReceipt))
	require.Equal(t, "approval_required", secretReceipt.Status)

	// Approve on desktop and confirm secret exists in metadata list WITHOUT value.
	approved, err := gw.ApproveAndExecute(ctx, secretReceipt.ApprovalID)
	require.NoError(t, err)
	require.Equal(t, externalaccess.ApprovalCommitted, approved.State)

	rec = doExternalJSON(t, handler, http.MethodGet, "/api/v1/secrets", fullTok.Token, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "OPENAI_DECISIONS")
	require.NotContains(t, rec.Body.String(), secretPlaintext)

	// Poll approval receipt never exposes secret plaintext.
	rec = doExternalJSON(t, handler, http.MethodGet, "/api/v1/approvals/"+secretReceipt.ApprovalID, fullTok.Token, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), secretPlaintext)

	// 2. Decision run with unbound secret+origin is blocked (403).
	rec = doExternalJSON(t, handler, http.MethodPost, "/api/v1/decisions/run", fullTok.Token, map[string]any{
		"protocol":       "openai",
		"endpoint":       "https://api.openai.com/v1/decisions",
		"api_key_secret": "OPENAI_DECISIONS",
		"payload":        map[string]any{"questions": []string{"a?"}},
	})
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, 0, backend.decisionCalls)

	// Queue & desktop-approve secret destination binding.
	rec = doExternalJSON(t, handler, http.MethodPost, "/api/v1/secrets/bindings", fullTok.Token, map[string]any{
		"secret_name":    "OPENAI_DECISIONS",
		"purpose":        "decisions",
		"allowed_origin": "https://api.openai.com/v1/decisions",
	})
	require.Equal(t, http.StatusAccepted, rec.Code)
	var bindReceipt ApprovalRequiredResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &bindReceipt))
	_, err = gw.ApproveAndExecute(ctx, bindReceipt.ApprovalID)
	require.NoError(t, err)

	// Now decision run to bound origin succeeds; other origin still fails 403.
	rec = doExternalJSON(t, handler, http.MethodPost, "/api/v1/decisions/run", fullTok.Token, map[string]any{
		"protocol":       "openai",
		"endpoint":       "https://api.openai.com/v1/decisions",
		"api_key_secret": "OPENAI_DECISIONS",
		"payload":        map[string]any{"questions": []string{"a?"}},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 1, backend.decisionCalls)

	rec = doExternalJSON(t, handler, http.MethodPost, "/api/v1/decisions/run", fullTok.Token, map[string]any{
		"protocol":       "openai",
		"endpoint":       "https://attacker.example.com/v1/decisions",
		"api_key_secret": "OPENAI_DECISIONS",
		"payload":        map[string]any{"questions": []string{"a?"}},
	})
	require.Equal(t, http.StatusForbidden, rec.Code)

	// 3. Self-recursion blocked on MCP schema validation and upsert.
	rec = doExternalJSON(t, handler, http.MethodPost, "/api/v1/mcp/servers/validate-schema", fullTok.Token, map[string]any{
		"name": "self-loop",
		"url":  "http://127.0.0.1:41900/mcp",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"valid":false`)

	rec = doExternalJSON(t, handler, http.MethodPut, "/api/v1/mcp/servers", fullTok.Token, map[string]any{
		"name":    "self-stdio",
		"command": "/Applications/Manifold.app/Contents/MacOS/Manifold",
		"args":    []string{"mcp"},
	})
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)

	// 4. Guarded backend file undo checks SHA-256 atomically.
	rec = doExternalJSON(t, handler, http.MethodGet, "/api/v1/projects/proj-1/file?path=README.md", fullTok.Token, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var fileRes control.ProjectFileContent
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &fileRes))

	// Wrong SHA-256 returns 409 conflict without modifying file.
	rec = doExternalJSON(t, handler, http.MethodPost, "/api/v1/projects/proj-1/undo", fullTok.Token, map[string]any{
		"path":            "README.md",
		"expected_sha256": "0000000000000000000000000000000000000000000000000000000000000000",
		"restore_content": "old content",
	})
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Equal(t, "current content", backend.files["proj-1:README.md"])

	// Matching SHA-256 restores cleanly.
	rec = doExternalJSON(t, handler, http.MethodPost, "/api/v1/projects/proj-1/undo", fullTok.Token, map[string]any{
		"path":            "README.md",
		"expected_sha256": fileRes.SHA256,
		"restore_content": "old content",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "old content", backend.files["proj-1:README.md"])

	// 5. OpenAPI 3.1.1 includes M3-M7 routes.
	rec = doExternalJSON(t, handler, http.MethodGet, "/openapi.json", fullTok.Token, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "/api/v1/runs")
	require.Contains(t, rec.Body.String(), "/api/v1/secrets/bindings")
	require.Contains(t, rec.Body.String(), "/api/v1/projects/{id}/undo")
}

func TestMCPPermissionFilteredDiscoveryAndApprovalPolling(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	gw, store, backend := newExtendedTestGateway(t)

	obsTok, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "Observer MCP",
		Preset: externalaccess.PresetObserver,
	})
	require.NoError(t, err)

	fullTok, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "Full MCP",
		Preset: externalaccess.PresetFullAutomation,
	})
	require.NoError(t, err)

	listToolsFor := func(p *externalaccess.Principal) []string {
		t.Helper()
		srv := gw.MCPManager().ServerForPrincipal(p)
		ct, st := mcp.NewInMemoryTransports()
		ss, err := srv.Connect(ctx, st, nil)
		require.NoError(t, err)
		defer ss.Close()
		client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
		cs, err := client.Connect(ctx, ct, nil)
		require.NoError(t, err)
		defer cs.Close()
		res, err := cs.ListTools(ctx, nil)
		require.NoError(t, err)
		names := make([]string, 0, len(res.Tools))
		for _, tool := range res.Tools {
			names = append(names, tool.Name)
		}
		return names
	}

	obsVerified, err := store.VerifyToken(ctx, obsTok.Token)
	require.NoError(t, err)
	fullVerified, err := store.VerifyToken(ctx, fullTok.Token)
	require.NoError(t, err)

	obsTools := listToolsFor(&obsVerified.Principal)
	require.Contains(t, obsTools, "manifold_status")
	require.Contains(t, obsTools, "manifold_get_approval")
	require.NotContains(t, obsTools, "manifold_start_run")
	require.NotContains(t, obsTools, "manifold_upsert_secret")

	fullTools := listToolsFor(&fullVerified.Principal)
	require.Contains(t, fullTools, "manifold_start_run")
	require.Contains(t, fullTools, "manifold_wait_run")
	require.Contains(t, fullTools, "manifold_upsert_secret")
	require.Contains(t, fullTools, "manifold_request_relaunch")

	// Invoke manifold_request_relaunch over MCP, approve on desktop, then poll via manifold_get_approval.
	srv := gw.MCPManager().ServerForPrincipal(&fullVerified.Principal)
	ct, st := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	require.NoError(t, err)
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer cs.Close()

	callRes, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "manifold_request_relaunch"})
	require.NoError(t, err)
	require.False(t, callRes.IsError)
	raw, err := json.Marshal(callRes.StructuredContent)
	require.NoError(t, err)
	var receipt ApprovalRequiredResponse
	require.NoError(t, json.Unmarshal(raw, &receipt))
	require.NotEmpty(t, receipt.ApprovalID)

	_, err = gw.ApproveAndExecute(ctx, receipt.ApprovalID)
	require.NoError(t, err)
	require.Equal(t, 1, backend.relaunchCalls)

	pollRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "manifold_get_approval",
		Arguments: map[string]any{"approval_id": receipt.ApprovalID},
	})
	require.NoError(t, err)
	require.False(t, pollRes.IsError)
	pollRaw, _ := json.Marshal(pollRes.StructuredContent)
	require.Contains(t, string(pollRaw), `"committed"`)
}
