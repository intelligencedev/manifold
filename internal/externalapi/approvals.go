package externalapi

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"manifold/internal/control"
	"manifold/internal/externalaccess"
)

// ApprovalRequiredResponse is returned immediately when an operation requires
// interactive desktop confirmation (never holding locks or workers while waiting).
type ApprovalRequiredResponse struct {
	Status           string `json:"status"`
	ApprovalID       string `json:"approval_id"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
	Operation        string `json:"operation"`
	Summary          string `json:"summary"`
}

// SecretBindApprovalPayload is the stored normalized payload for `secrets.bind`.
type SecretBindApprovalPayload struct {
	SecretName    string `json:"secret_name"`
	Purpose       string `json:"purpose"`
	AllowedOrigin string `json:"allowed_origin"`
}

// RollbackApprovalPayload is the stored normalized payload for `settings.rollback`.
type RollbackApprovalPayload struct {
	ExpectedRevision uint64 `json:"expected_revision"`
}

// NameTargetPayload is the stored normalized payload for single-identifier delete operations.
type NameTargetPayload struct {
	Name string `json:"name"`
}

// QueueApproval records a single-use human approval transaction and returns the immediate receipt.
func (g *Gateway) QueueApproval(
	ctx context.Context,
	p externalaccess.Principal,
	operation, resourceType, resourceID, summary string,
	expectedRev uint64,
	payload any,
) (ApprovalRequiredResponse, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return ApprovalRequiredResponse{}, control.NewError(control.CodeInvalidRequest, "could not encode approval payload", err)
	}
	rec, err := g.store.CreateApproval(ctx, externalaccess.ApprovalRecord{
		PrincipalID:      p.ID,
		PrincipalLabel:   p.Label,
		Operation:        operation,
		ResourceType:     resourceType,
		ResourceID:       resourceID,
		Summary:          summary,
		RequestDigest:    externalaccess.RequestDigest(raw),
		ExpectedRevision: expectedRev,
		PayloadJSON:      raw,
	})
	if err != nil {
		return ApprovalRequiredResponse{}, control.NewError(control.CodeServiceUnavailable, "could not queue approval", err)
	}
	_ = g.store.RecordAudit(ctx, externalaccess.AuditEvent{
		PrincipalID:    p.ID,
		PrincipalLabel: p.Label,
		Operation:      operation,
		Transport:      "approval",
		ResourceType:   resourceType,
		ResourceID:     rec.ApprovalID,
		Decision:       "pending_approval",
		ResultCode:     "approval_required",
	})
	ttlSec := int(time.Until(rec.ExpiresAt).Seconds())
	if ttlSec < 1 {
		ttlSec = int(externalaccess.DefaultApprovalTTL.Seconds())
	}
	return ApprovalRequiredResponse{
		Status:           "approval_required",
		ApprovalID:       rec.ApprovalID,
		ExpiresInSeconds: ttlSec,
		Operation:        operation,
		Summary:          summary,
	}, nil
}

// ApproveAndExecute atomically claims a pending approval (initiated from the desktop UI),
// executes the stored normalized operation against control.Service, and records the receipt.
func (g *Gateway) ApproveAndExecute(ctx context.Context, approvalID string) (*externalaccess.ApprovalRecord, error) {
	rec, err := g.store.ClaimApprovalForExecution(ctx, approvalID)
	if err != nil {
		return nil, err
	}

	result, execErr := g.executeApprovedOperation(ctx, rec)
	if execErr != nil {
		ce := control.AsError(execErr)
		_ = g.store.CompleteApproval(ctx, rec.ApprovalID, externalaccess.ApprovalFailed, nil, ce.Message)
		_ = g.store.RecordAudit(ctx, externalaccess.AuditEvent{
			PrincipalID:    rec.PrincipalID,
			PrincipalLabel: rec.PrincipalLabel,
			Operation:      rec.Operation,
			Transport:      "desktop_approval",
			ResourceType:   rec.ResourceType,
			ResourceID:     rec.ApprovalID,
			Decision:       "allow",
			ResultCode:     string(ce.Code),
		})
		updated, _ := g.store.GetApproval(ctx, rec.ApprovalID, "")
		return updated, ce
	}

	resultBytes, _ := json.Marshal(result)
	_ = g.store.CompleteApproval(ctx, rec.ApprovalID, externalaccess.ApprovalCommitted, resultBytes, "")
	_ = g.store.RecordAudit(ctx, externalaccess.AuditEvent{
		PrincipalID:    rec.PrincipalID,
		PrincipalLabel: rec.PrincipalLabel,
		Operation:      rec.Operation,
		Transport:      "desktop_approval",
		ResourceType:   rec.ResourceType,
		ResourceID:     rec.ApprovalID,
		Decision:       "allow",
		ResultCode:     "committed",
	})
	return g.store.GetApproval(ctx, rec.ApprovalID, "")
}

// DenyApproval denies a pending approval from the desktop UI.
func (g *Gateway) DenyApproval(ctx context.Context, approvalID string) error {
	return g.store.DenyApproval(ctx, approvalID)
}

func (g *Gateway) executeApprovedOperation(ctx context.Context, rec *externalaccess.ApprovalRecord) (any, error) {
	switch rec.Operation {
	case "execution.update":
		var in control.ExecutionSettingsUpdateInput
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt execution approval payload", err)
		}
		return g.svc.UpdateExecution(ctx, in)

	case "prompts.update":
		var in control.PromptsUpdateInput
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt prompts approval payload", err)
		}
		return g.svc.UpdatePrompts(ctx, in)

	case "settings.rollback":
		var in RollbackApprovalPayload
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt rollback payload", err)
		}
		return g.svc.RollbackSettings(ctx, in.ExpectedRevision)

	case "agents.upsert":
		var in control.AgentUpsertInput
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt agent payload", err)
		}
		return g.svc.UpsertAgent(ctx, in)

	case "agents.delete":
		var in NameTargetPayload
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt delete payload", err)
		}
		if err := g.svc.DeleteAgent(ctx, in.Name); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true, "name": in.Name}, nil

	case "teams.upsert":
		var in control.TeamUpsertInput
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt team payload", err)
		}
		return g.svc.UpsertTeam(ctx, in)

	case "teams.delete":
		var in NameTargetPayload
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt team delete payload", err)
		}
		if err := g.svc.DeleteTeam(ctx, in.Name); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true, "name": in.Name}, nil

	case "workflows.upsert":
		var in control.WorkflowUpsertInput
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt workflow payload", err)
		}
		return g.svc.UpsertWorkflow(ctx, in)

	case "workflows.delete":
		var in NameTargetPayload
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt workflow delete payload", err)
		}
		if err := g.svc.DeleteWorkflow(ctx, in.Name); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true, "id": in.Name}, nil

	case "pulse.upsert":
		var in control.PulseTaskUpsertInput
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt pulse task payload", err)
		}
		return g.svc.UpsertPulseTask(ctx, in)

	case "pulse.delete":
		var in NameTargetPayload
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt pulse delete payload", err)
		}
		if err := g.svc.DeletePulseTask(ctx, in.Name); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true, "id": in.Name}, nil

	case "secrets.upsert":
		var in control.SecretUpsertInput
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt secret payload", err)
		}
		return g.svc.UpsertSecret(ctx, in)

	case "secrets.delete":
		var in NameTargetPayload
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt secret delete payload", err)
		}
		if err := g.svc.DeleteSecret(ctx, in.Name); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true, "name": in.Name}, nil

	case "secrets.bind":
		var in SecretBindApprovalPayload
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt secret binding payload", err)
		}
		if err := g.store.ApproveSecretDestination(ctx, in.SecretName, in.Purpose, in.AllowedOrigin, "desktop"); err != nil {
			return nil, err
		}
		return map[string]any{"bound": true, "secret_name": in.SecretName, "purpose": in.Purpose, "allowed_origin": in.AllowedOrigin}, nil

	case "mcp.upsert":
		var in control.MCPServerUpsertInput
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt MCP server payload", err)
		}
		cfg, _ := g.store.GetConfig(ctx)
		if err := externalaccess.ValidateNotSelfMCP(in.URL, in.Command, in.Args, cfg.Port); err != nil {
			return nil, err
		}
		return g.svc.UpsertMCPServer(ctx, in)

	case "mcp.delete":
		var in NameTargetPayload
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt MCP delete payload", err)
		}
		if err := g.svc.DeleteMCPServer(ctx, in.Name); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true, "name": in.Name}, nil

	case "projects.mount":
		var in control.ProjectMountRequestInput
		if err := json.Unmarshal(rec.PayloadJSON, &in); err != nil {
			return nil, control.NewError(control.CodeInvalidRequest, "corrupt mount payload", err)
		}
		return g.svc.MountProject(ctx, in.Name, in.RootPath)

	case "relaunch.request":
		if err := g.svc.Relaunch(ctx); err != nil {
			return nil, err
		}
		return map[string]any{"relaunching": true}, nil

	default:
		return nil, control.NewError(control.CodeInvalidRequest, fmt.Sprintf("unsupported approval operation %q", rec.Operation), nil)
	}
}
