package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/agent/inputrequest"
	"manifold/internal/control"
	"manifold/internal/desktopauth"
	"manifold/internal/externalaccess"
	"manifold/internal/externalapi"
	"manifold/internal/observability"
	"manifold/internal/profile"
)

func (a *app) externalAccessDir() (string, error) {
	if a != nil && a.desktopSettings != nil && strings.TrimSpace(a.desktopSettings.dir) != "" {
		return a.desktopSettings.dir, nil
	}
	return profile.Directory()
}

func (a *app) initExternalAccess(ctx context.Context) {
	if a == nil || !a.singleUser {
		return
	}
	dir, err := a.externalAccessDir()
	if err != nil {
		log.Warn().Err(err).Msg("external access disabled: could not resolve profile directory")
		return
	}
	storePath := filepath.Join(dir, externalaccess.StoreFilename)
	store, err := externalaccess.OpenStore(ctx, storePath)
	if err != nil {
		log.Warn().Err(err).Msg("external access disabled: could not open security store")
		return
	}
	a.externalStore = store
	adapter := appControlAdapter{app: a}
	svc := control.NewService(control.Dependencies{
		Status:   adapter,
		Agents:   adapter,
		Projects: adapter,
		Pricing:  adapter,
		Extended: control.ExtendedDependencies{
			Runs:          adapter,
			Sessions:      adapter,
			Teams:         adapter,
			Workflows:     adapter,
			Pulse:         adapter,
			Memory:        adapter,
			ProjectFiles:  adapter,
			Settings:      adapter,
			AgentMutator:  adapter,
			Secrets:       adapter,
			MCPServers:    adapter,
			Decisions:     adapter,
			Observability: adapter,
			ComputerUse:   adapter,
			Relaunch:      adapter.RequestRelaunch,
		},
	})
	gw := externalapi.NewGateway(svc, store)
	a.externalGateway = gw

	activeGen := activeDBGeneration()
	if err := gw.Initialize(ctx, activeGen); err != nil {
		log.Warn().Err(err).Msg("external access initialization warning")
	}
}

func activeDBGeneration() string {
	loc := profile.ActiveLocations()
	if strings.TrimSpace(loc.Database) != "" {
		return loc.Database
	}
	return "manifold.db"
}

type appControlAdapter struct {
	app *app
}

func (ad appControlAdapter) Status(context.Context) (control.Status, error) {
	return control.Status{
		Status:             "ok",
		Version:            "0.1.0",
		Ready:              ad.app != nil,
		ActiveDBGeneration: activeDBGeneration(),
	}, nil
}

func (ad appControlAdapter) ListAgents(ctx context.Context) ([]control.AgentSummary, error) {
	if ad.app == nil || ad.app.specStore == nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "agent store unavailable", nil)
	}
	list, err := ad.app.specStore.ListForDisplay(ctx, systemUserID)
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not list agents", err)
	}
	out := make([]control.AgentSummary, 0, len(list))
	for _, ag := range list {
		out = append(out, control.AgentSummary{
			Name:           ag.Name,
			Description:    ag.Description,
			Provider:       ag.Provider,
			Model:          ag.Model,
			Paused:         ag.Paused,
			EnableTools:    ag.EnableTools,
			DesktopControl: ag.DesktopControl,
		})
	}
	return out, nil
}

func (ad appControlAdapter) GetAgent(ctx context.Context, name string) (control.AgentDetail, error) {
	if ad.app == nil || ad.app.specStore == nil {
		return control.AgentDetail{}, control.NewError(control.CodeServiceUnavailable, "agent store unavailable", nil)
	}
	ag, found, err := ad.app.specStore.GetForDisplay(ctx, systemUserID, name)
	if err != nil {
		return control.AgentDetail{}, control.NewError(control.CodeServiceUnavailable, "could not read agent", err)
	}
	if !found {
		return control.AgentDetail{}, control.NewError(control.CodeNotFound, "agent not found", nil)
	}
	return control.AgentDetail{
		Name:           ag.Name,
		Description:    ag.Description,
		Provider:       ag.Provider,
		Model:          ag.Model,
		Paused:         ag.Paused,
		EnableTools:    ag.EnableTools,
		AllowTools:     ag.AllowTools,
		DesktopControl: ag.DesktopControl,
	}, nil
}

func (ad appControlAdapter) ListProjects(ctx context.Context) ([]control.ProjectSummary, error) {
	if ad.app == nil || ad.app.projectsService == nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "project service unavailable", nil)
	}
	list, err := ad.app.projectsService.ListProjects(ctx, systemUserID)
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not list projects", err)
	}
	out := make([]control.ProjectSummary, 0, len(list))
	for _, p := range list {
		out = append(out, control.ProjectSummary{
			ID:        p.ID,
			Name:      p.Name,
			Mounted:   p.Mounted,
			UpdatedAt: p.UpdatedAt,
		})
	}
	return out, nil
}

func (ad appControlAdapter) GetPricing(context.Context) (uint64, []observability.PriceRule, error) {
	if ad.app == nil || ad.app.desktopSettings == nil {
		return 0, nil, control.NewError(control.CodeServiceUnavailable, "desktop settings unavailable", nil)
	}
	ad.app.settingsMu.Lock()
	defer ad.app.settingsMu.Unlock()
	rules := ad.app.desktopSettings.current.Prices
	if rules == nil {
		rules = []observability.PriceRule{}
	}
	return ad.app.desktopSettings.current.Revision, rules, nil
}

func (ad appControlAdapter) UpdatePricing(_ context.Context, expectedRevision uint64, rules []observability.PriceRule) (uint64, []observability.PriceRule, error) {
	if ad.app == nil || ad.app.desktopSettings == nil {
		return 0, nil, control.NewError(control.CodeServiceUnavailable, "desktop settings unavailable", nil)
	}
	target, ok := ad.app.recorder.(interface {
		SetPrices(*observability.PriceBook)
	})
	if !ok {
		return 0, nil, control.NewError(control.CodeServiceUnavailable, "pricing recorder unavailable", nil)
	}
	prices, err := observability.CompilePrices(rules)
	if err != nil {
		return 0, nil, control.NewError(control.CodeValidationFailed, "invalid pricing rules", err)
	}

	ad.app.settingsMu.Lock()
	defer ad.app.settingsMu.Unlock()
	if ad.app.desktopSettings.current.Revision != expectedRevision {
		return 0, nil, control.NewError(control.CodeRevisionConflict, "pricing settings changed since revision "+strconv.FormatUint(expectedRevision, 10), errStaleRevision)
	}
	if err := ad.app.desktopSettings.commitPreferences(expectedRevision, func(doc *settingsDocument) {
		doc.Prices = rules
	}); err != nil {
		if errors.Is(err, errStaleRevision) {
			return 0, nil, control.NewError(control.CodeRevisionConflict, "stale pricing revision", err)
		}
		return 0, nil, control.NewError(control.CodeServiceUnavailable, "could not save pricing settings", err)
	}
	target.SetPrices(prices)
	saved := ad.app.desktopSettings.current.Prices
	if saved == nil {
		saved = []observability.PriceRule{}
	}
	return ad.app.desktopSettings.current.Revision, saved, nil
}

// --- Private Desktop-Only Admin Handlers (NEVER mounted on the external listener) ---

func (a *app) requireDesktopExternalAdmin(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if !a.singleUser || !desktopauth.Verified(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", http.StatusForbidden)
		return false
	}
	if a.externalStore == nil || a.externalGateway == nil {
		http.Error(w, "External access storage unavailable", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (a *app) externalAccessSettingsHandler(w http.ResponseWriter, r *http.Request) {
	if !a.requireDesktopExternalAdmin(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"status":                a.externalGateway.Status(r.Context()),
			"supported_permissions": externalaccess.SupportedPermissions(),
		})
	case http.MethodPut:
		var in struct {
			Enabled bool `json:"enabled"`
			Paused  bool `json:"paused"`
			Port    int  `json:"port"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil || dec.Decode(new(any)) != io.EOF {
			writeError(w, http.StatusBadRequest, errors.New("invalid external access settings payload"))
			return
		}
		if in.Port == 0 {
			in.Port = externalaccess.DefaultPort
		}
		st, err := a.externalGateway.ApplyConfig(r.Context(), in.Enabled, in.Paused, in.Port)
		if err != nil {
			ce := control.AsError(err)
			writeJSON(w, ce.HTTPStatus(), map[string]any{
				"error":  ce.Message,
				"status": st,
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":                st,
			"supported_permissions": externalaccess.SupportedPermissions(),
		})
	default:
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func writeExternalAdminJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *app) externalAccessTokensHandler(w http.ResponseWriter, r *http.Request) {
	if !a.requireDesktopExternalAdmin(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		list, err := a.externalStore.ListPrincipals(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, errors.New("could not load external tokens"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"tokens": list})
	case http.MethodPost:
		var in externalaccess.CreateTokenInput
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil || dec.Decode(new(any)) != io.EOF {
			writeError(w, http.StatusBadRequest, errors.New("invalid token creation payload"))
			return
		}
		created, err := a.externalStore.CreateToken(r.Context(), in)
		if err != nil {
			ce := control.AsError(err)
			writeError(w, ce.HTTPStatus(), errors.New(ce.Message))
			return
		}
		// One-time plaintext token reveal: must bypass writeJSON's generic key redactor
		// (which replaces any "token" field with "[REDACTED]") while keeping Cache-Control: no-store
		// and desktop-only auth. Subsequent GET /tokens calls never return the secret.
		writeExternalAdminJSON(w, http.StatusCreated, created)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (a *app) externalAccessTokenDetailHandler(w http.ResponseWriter, r *http.Request) {
	if !a.requireDesktopExternalAdmin(w, r) {
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/settings/external-access/tokens/"), "/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := a.externalGateway.RevokePrincipal(r.Context(), id); err != nil {
		ce := control.AsError(err)
		writeError(w, ce.HTTPStatus(), errors.New(ce.Message))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true, "id": id})
}

func (a *app) externalAccessAuditHandler(w http.ResponseWriter, r *http.Request) {
	if !a.requireDesktopExternalAdmin(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 200 {
			limit = parsed
		}
	}
	events, err := a.externalStore.ListAudit(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("could not load external access audit log"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (a *app) recordExternalInputRequest(ctx context.Context, runID string, req inputrequest.Request) {
	if a == nil || a.externalStore == nil {
		return
	}
	owner, err := a.externalStore.GetRunOwner(ctx, "", runID)
	if err != nil || owner == nil {
		return
	}
	_ = a.externalStore.RegisterInputRequest(ctx, externalaccess.PendingInputRecord{
		RequestID:   req.ID,
		RunID:       runID,
		PrincipalID: owner.PrincipalID,
		Kind:        req.Kind,
	})
}

func (a *app) externalAccessApprovalsHandler(w http.ResponseWriter, r *http.Request) {
	if !a.requireDesktopExternalAdmin(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	all, err := a.externalStore.ListApprovals(r.Context(), 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("could not load external approvals"))
		return
	}
	items := make([]externalaccess.ApprovalRecord, 0, len(all))
	for _, rec := range all {
		if status != "" && string(rec.State) != status {
			continue
		}
		// Never expose raw approval payloads containing write-only secret values.
		rec.PayloadJSON = nil
		items = append(items, rec)
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": items})
}

func (a *app) externalAccessApprovalDetailHandler(w http.ResponseWriter, r *http.Request) {
	if !a.requireDesktopExternalAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/settings/external-access/approvals/"), "/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
		http.NotFound(w, r)
		return
	}
	approvalID := parts[0]
	action := parts[1]
	switch action {
	case "approve":
		rec, err := a.externalGateway.ApproveAndExecute(r.Context(), approvalID)
		if err != nil {
			ce := control.AsError(err)
			if rec != nil {
				rec.PayloadJSON = nil
			}
			writeJSON(w, ce.HTTPStatus(), map[string]any{
				"error":    ce.Message,
				"approval": rec,
			})
			return
		}
		if rec != nil {
			rec.PayloadJSON = nil
		}
		writeJSON(w, http.StatusOK, map[string]any{"approval": rec})
	case "deny":
		if err := a.externalGateway.DenyApproval(r.Context(), approvalID); err != nil {
			ce := control.AsError(err)
			writeError(w, ce.HTTPStatus(), errors.New(ce.Message))
			return
		}
		rec, _ := a.externalStore.GetApproval(r.Context(), approvalID, "")
		if rec != nil {
			rec.PayloadJSON = nil
		}
		writeJSON(w, http.StatusOK, map[string]any{"approval": rec})
	default:
		http.NotFound(w, r)
	}
}

func (a *app) externalAccessSecretBindingsHandler(w http.ResponseWriter, r *http.Request) {
	if !a.requireDesktopExternalAdmin(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	items, err := a.externalStore.ListSecretBindings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("could not load secret bindings"))
		return
	}
	// SecretBinding contains only secret_name (operator label), never a secret value;
	// bypass writeJSON's generic key redactor so secret_name is not replaced with "[REDACTED]".
	writeExternalAdminJSON(w, http.StatusOK, map[string]any{"bindings": items})
}

func (a *app) closeExternalAccess() {
	if a == nil {
		return
	}
	if a.externalGateway != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := a.externalGateway.Shutdown(ctx); err != nil {
			log.Warn().Err(err).Msg("shutdown external access gateway")
		}
		cancel()
	}
	if a.externalStore != nil {
		if err := a.externalStore.Close(); err != nil {
			log.Warn().Err(err).Msg("close external access store")
		}
	}
}
