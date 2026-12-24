package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manifold/internal/control"
	"manifold/internal/externalaccess"
	"manifold/internal/observability"
)

const (
	defaultSessionTimeout = 15 * time.Minute
	serverName            = "manifold-desktop"
	serverVersion         = "0.1.0"
)

type serverKey struct {
	principalID   string
	grantRevision uint64
}

// Manager owns immutable per-(principal, grant_revision) MCP servers so each
// caller only discovers tools and resources permitted by its grant, and active
// sessions can be closed immediately on revocation, pause, or shutdown.
type Manager struct {
	svc     *control.Service
	store   *externalaccess.Store
	handler http.Handler

	mu      sync.Mutex
	servers map[serverKey]*mcp.Server
}

// NewManager creates an MCP server manager backed by control.Service and externalaccess.Store.
func NewManager(svc *control.Service, store *externalaccess.Store) *Manager {
	m := &Manager{
		svc:     svc,
		store:   store,
		servers: make(map[serverKey]*mcp.Server),
	}
	m.handler = mcp.NewStreamableHTTPHandler(m.serverForRequest, &mcp.StreamableHTTPOptions{
		SessionTimeout: defaultSessionTimeout,
	})
	return m
}

// HTTPHandler returns the Streamable HTTP MCP handler. Callers MUST wrap it
// with strict Host, Origin, rate-limit, and Bearer authentication middleware.
func (m *Manager) HTTPHandler() http.Handler {
	return m.handler
}

// ServerForPrincipal returns (or builds) the immutable MCP server for p.
// Exported for in-memory transport tests in addition to Streamable HTTP.
func (m *Manager) ServerForPrincipal(p *externalaccess.Principal) *mcp.Server {
	if p == nil {
		return nil
	}
	key := serverKey{principalID: p.ID, grantRevision: p.GrantRevision}
	m.mu.Lock()
	defer m.mu.Unlock()
	if srv, ok := m.servers[key]; ok {
		return srv
	}
	srv := m.buildServer(*p)
	m.servers[key] = srv
	return srv
}

func (m *Manager) serverForRequest(r *http.Request) *mcp.Server {
	p := externalaccess.PrincipalFromContext(r.Context())
	if p == nil {
		return nil
	}
	return m.ServerForPrincipal(p)
}

// InvalidatePrincipal closes every active MCP session owned by principalID.
func (m *Manager) InvalidatePrincipal(principalID string) {
	m.mu.Lock()
	var victims []*mcp.Server
	for key, srv := range m.servers {
		if key.principalID == principalID {
			victims = append(victims, srv)
			delete(m.servers, key)
		}
	}
	m.mu.Unlock()
	for _, srv := range victims {
		closeServerSessions(srv)
	}
}

// CloseAll closes every active MCP session across all principals (used on pause/shutdown).
func (m *Manager) CloseAll() {
	m.mu.Lock()
	victims := make([]*mcp.Server, 0, len(m.servers))
	for key, srv := range m.servers {
		victims = append(victims, srv)
		delete(m.servers, key)
	}
	m.mu.Unlock()
	for _, srv := range victims {
		closeServerSessions(srv)
	}
}

func closeServerSessions(srv *mcp.Server) {
	if srv == nil {
		return
	}
	for session := range srv.Sessions() {
		_ = session.Close()
	}
}

type emptyInput struct{}

type agentsOutput struct {
	Agents []control.AgentSummary `json:"agents"`
}

type getAgentInput struct {
	Name string `json:"name" jsonschema:"Name of the agent to inspect"`
}

type projectsOutput struct {
	Projects []control.ProjectSummary `json:"projects"`
}

type pricingValidateInput struct {
	Rules []observability.PriceRule `json:"rules" jsonschema:"Candidate pricing rules to validate"`
}

type pricingUpdateInput struct {
	ExpectedRevision uint64                    `json:"expected_revision" jsonschema:"Expected current settings revision for optimistic concurrency"`
	Rules            []observability.PriceRule `json:"rules" jsonschema:"Replacement pricing rules"`
	IdempotencyKey   string                    `json:"idempotency_key" jsonschema:"Client-generated idempotency key for safe retries"`
}

type capabilitiesPayload struct {
	PrincipalID   string                        `json:"principal_id"`
	Label         string                        `json:"label"`
	Preset        externalaccess.Preset         `json:"preset"`
	GrantRevision uint64                        `json:"grant_revision"`
	Permissions   []externalaccess.Permission   `json:"permissions"`
	Grants        externalaccess.ResourceGrants `json:"grants"`
}

func boolPtr(v bool) *bool { return &v }

func (m *Manager) buildServer(p externalaccess.Principal) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    serverName,
		Version: serverVersion,
	}, nil)

	// Always expose caller capabilities resource.
	srv.AddResource(&mcp.Resource{
		URI:         "manifold://capabilities",
		Name:        "capabilities",
		Title:       "Authorized Capabilities",
		Description: "Effective permissions, preset, and resource constraints for the authenticated Manifold token.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		payload := capabilitiesPayload{
			PrincipalID:   p.ID,
			Label:         p.Label,
			Preset:        p.Preset,
			GrantRevision: p.GrantRevision,
			Permissions:   p.Permissions,
			Grants:        p.Grants,
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "application/json",
				Text:     string(raw),
			}},
		}, nil
	})

	if p.Has(externalaccess.PermStatusRead) {
		srv.AddResource(&mcp.Resource{
			URI:         "manifold://status",
			Name:        "status",
			Title:       "Manifold Status",
			Description: "Operational health and active database generation metadata.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			status, err := m.svc.Status(ctx)
			if err != nil {
				return nil, err
			}
			raw, err := json.Marshal(status)
			if err != nil {
				return nil, err
			}
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{
					URI:      req.Params.URI,
					MIMEType: "application/json",
					Text:     string(raw),
				}},
			}, nil
		})

		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_status",
			Description: "Inspect Manifold operational health, readiness, version, and active database generation.",
			Annotations: &mcp.ToolAnnotations{
				Title:         "Get Manifold Status",
				ReadOnlyHint:  true,
				OpenWorldHint: boolPtr(false),
			},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, control.Status, error) {
			return auditedCall(ctx, m.store, p, "status.read", "system", "", externalaccess.PermStatusRead, func() (control.Status, error) {
				return m.svc.Status(ctx)
			})
		})
	}

	if p.Has(externalaccess.PermAgentsRead) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_list_agents",
			Description: "List authorized Manifold agents (safe metadata only, excluding credentials and raw prompts).",
			Annotations: &mcp.ToolAnnotations{
				Title:         "List Agents",
				ReadOnlyHint:  true,
				OpenWorldHint: boolPtr(false),
			},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, agentsOutput, error) {
			return auditedCall(ctx, m.store, p, "agents.list", "agent", "", externalaccess.PermAgentsRead, func() (agentsOutput, error) {
				list, err := m.svc.ListAgents(ctx, p.Grants.Agents)
				if err != nil {
					return agentsOutput{}, err
				}
				return agentsOutput{Agents: list}, nil
			})
		})

		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_get_agent",
			Description: "Inspect one authorized Manifold agent's safe configuration metadata.",
			Annotations: &mcp.ToolAnnotations{
				Title:         "Get Agent",
				ReadOnlyHint:  true,
				OpenWorldHint: boolPtr(false),
			},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in getAgentInput) (*mcp.CallToolResult, control.AgentDetail, error) {
			return auditedCall(ctx, m.store, p, "agents.get", "agent", in.Name, externalaccess.PermAgentsRead, func() (control.AgentDetail, error) {
				return m.svc.GetAgent(ctx, in.Name, p.Grants.Agents)
			})
		})
	}

	if p.Has(externalaccess.PermProjectsRead) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_list_projects",
			Description: "List authorized Manifold projects (omitting absolute host filesystem paths).",
			Annotations: &mcp.ToolAnnotations{
				Title:         "List Projects",
				ReadOnlyHint:  true,
				OpenWorldHint: boolPtr(false),
			},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, projectsOutput, error) {
			return auditedCall(ctx, m.store, p, "projects.list", "project", "", externalaccess.PermProjectsRead, func() (projectsOutput, error) {
				list, err := m.svc.ListProjects(ctx, p.Grants.Projects)
				if err != nil {
					return projectsOutput{}, err
				}
				return projectsOutput{Projects: list}, nil
			})
		})
	}

	if p.Has(externalaccess.PermPricingRead) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_get_pricing",
			Description: "Read the current revisioned model pricing rules.",
			Annotations: &mcp.ToolAnnotations{
				Title:         "Get Pricing Settings",
				ReadOnlyHint:  true,
				OpenWorldHint: boolPtr(false),
			},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, control.PricingState, error) {
			return auditedCall(ctx, m.store, p, "pricing.get", "settings", "pricing", externalaccess.PermPricingRead, func() (control.PricingState, error) {
				return m.svc.GetPricing(ctx)
			})
		})
	}

	if p.Has(externalaccess.PermPricingWrite) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_validate_pricing",
			Description: "Validate candidate model pricing rules without saving or triggering side effects.",
			Annotations: &mcp.ToolAnnotations{
				Title:         "Validate Pricing Rules",
				ReadOnlyHint:  true,
				OpenWorldHint: boolPtr(false),
			},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in pricingValidateInput) (*mcp.CallToolResult, control.PricingValidationResult, error) {
			return auditedCall(ctx, m.store, p, "pricing.validate", "settings", "pricing", externalaccess.PermPricingWrite, func() (control.PricingValidationResult, error) {
				return m.svc.ValidatePricing(ctx, control.PricingValidationInput{Rules: in.Rules}), nil
			})
		})

		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_update_pricing",
			Description: "Update model pricing rules using optimistic concurrency (expected_revision) and an idempotency_key.",
			Annotations: &mcp.ToolAnnotations{
				Title:           "Update Pricing Rules",
				ReadOnlyHint:    false,
				DestructiveHint: boolPtr(false),
				IdempotentHint:  true,
				OpenWorldHint:   boolPtr(false),
			},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in pricingUpdateInput) (*mcp.CallToolResult, control.PricingState, error) {
			return auditedCall(ctx, m.store, p, "pricing.update", "settings", "pricing", externalaccess.PermPricingWrite, func() (control.PricingState, error) {
				return m.updatePricingIdempotent(ctx, p, control.PricingUpdateInput{
					ExpectedRevision: in.ExpectedRevision,
					Rules:            in.Rules,
					IdempotencyKey:   in.IdempotencyKey,
				})
			})
		})
	}

	m.registerExtendedTools(srv, p)

	return srv
}

func (m *Manager) updatePricingIdempotent(ctx context.Context, p externalaccess.Principal, in control.PricingUpdateInput) (control.PricingState, error) {
	if in.IdempotencyKey == "" {
		return control.PricingState{}, control.NewError(control.CodeInvalidRequest, "idempotency_key is required", nil)
	}
	payloadBytes, err := json.Marshal(struct {
		ExpectedRevision uint64                    `json:"expected_revision"`
		Rules            []observability.PriceRule `json:"rules"`
	}{ExpectedRevision: in.ExpectedRevision, Rules: in.Rules})
	if err != nil {
		return control.PricingState{}, control.NewError(control.CodeInvalidRequest, "invalid pricing payload", err)
	}
	digest := externalaccess.RequestDigest(payloadBytes)
	if m.store != nil {
		rec, err := m.store.LookupReceipt(ctx, p.ID, "pricing.update", in.IdempotencyKey)
		if err != nil {
			return control.PricingState{}, control.NewError(control.CodeServiceUnavailable, "idempotency lookup failed", err)
		}
		if rec != nil {
			if rec.RequestDigest != digest {
				return control.PricingState{}, control.NewError(control.CodeIdempotencyConflict, "idempotency_key already used with a different payload", nil)
			}
			var replayed control.PricingState
			if err := json.Unmarshal(rec.ResponseJSON, &replayed); err == nil {
				return replayed, nil
			}
		}
	}
	state, err := m.svc.UpdatePricing(ctx, in)
	if err != nil {
		return control.PricingState{}, err
	}
	if m.store != nil {
		if raw, err := json.Marshal(state); err == nil {
			_ = m.store.SaveReceipt(ctx, p.ID, "pricing.update", in.IdempotencyKey, digest, raw)
		}
	}
	return state, nil
}

func auditedCall[T any](
	ctx context.Context,
	store *externalaccess.Store,
	grant externalaccess.Principal,
	operation, resourceType, resourceID string,
	perm externalaccess.Permission,
	fn func() (T, error),
) (*mcp.CallToolResult, T, error) {
	var zero T
	start := time.Now()
	corrID := externalaccess.CorrelationIDFromContext(ctx)

	// Re-check effective principal from context if present (HTTP requests),
	// falling back to the server's bound grant (in-memory transport tests).
	effective := &grant
	if ctxPrincipal := externalaccess.PrincipalFromContext(ctx); ctxPrincipal != nil {
		effective = ctxPrincipal
	}
	if perm != "" && !effective.Has(perm) {
		recordMCPAudit(ctx, store, *effective, operation, resourceType, resourceID, "deny", string(control.CodePermissionDenied), time.Since(start), corrID)
		return nil, zero, fmt.Errorf("%s: missing required permission %s", control.CodePermissionDenied, perm)
	}

	out, err := fn()
	if err != nil {
		ce := control.AsError(err)
		recordMCPAudit(ctx, store, *effective, operation, resourceType, resourceID, "error", string(ce.Code), time.Since(start), corrID)
		return nil, zero, errors.New(string(ce.Code) + ": " + ce.Message)
	}
	recordMCPAudit(ctx, store, *effective, operation, resourceType, resourceID, "allow", "ok", time.Since(start), corrID)
	return nil, out, nil
}

func recordMCPAudit(
	ctx context.Context,
	store *externalaccess.Store,
	p externalaccess.Principal,
	operation, resourceType, resourceID, decision, resultCode string,
	dur time.Duration,
	corrID string,
) {
	if store == nil {
		return
	}
	_ = store.RecordAudit(ctx, externalaccess.AuditEvent{
		PrincipalID:    p.ID,
		PrincipalLabel: p.Label,
		Operation:      operation,
		Transport:      "mcp",
		ResourceType:   resourceType,
		ResourceID:     resourceID,
		Decision:       decision,
		ResultCode:     resultCode,
		DurationMs:     dur.Milliseconds(),
		CorrelationID:  corrID,
	})
}
