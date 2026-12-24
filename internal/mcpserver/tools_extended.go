package mcpserver

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manifold/internal/control"
	"manifold/internal/externalaccess"
)

// ApprovalReceipt is the structured response when an MCP tool queues a desktop approval.
type ApprovalReceipt struct {
	Status           string `json:"status"`
	ApprovalID       string `json:"approval_id"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
	Operation        string `json:"operation"`
	Summary          string `json:"summary"`
}

func (m *Manager) registerExtendedTools(srv *mcp.Server, p externalaccess.Principal) {
	// Approval polling is available to every authenticated principal for its own approvals.
	type getApprovalInput struct {
		ApprovalID string `json:"approval_id" jsonschema:"Approval transaction ID returned by an approval-gated tool"`
	}
	type approvalStatusOutput struct {
		ApprovalID     string                       `json:"approval_id"`
		PrincipalID    string                       `json:"principal_id"`
		PrincipalLabel string                       `json:"principal_label"`
		Operation      string                       `json:"operation"`
		ResourceType   string                       `json:"resource_type,omitempty"`
		ResourceID     string                       `json:"resource_id,omitempty"`
		Summary        string                       `json:"summary"`
		State          externalaccess.ApprovalState `json:"state"`
		Result         any                          `json:"result,omitempty"`
		ErrorMessage   string                       `json:"error,omitempty"`
		CreatedAt      time.Time                    `json:"created_at"`
		ExpiresAt      time.Time                    `json:"expires_at"`
		DecidedAt      *time.Time                   `json:"decided_at,omitempty"`
		ExecutedAt     *time.Time                   `json:"executed_at,omitempty"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "manifold_get_approval",
		Description: "Poll the status and result of a pending or completed desktop approval transaction you initiated.",
		Annotations: &mcp.ToolAnnotations{Title: "Get Approval Status", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getApprovalInput) (*mcp.CallToolResult, approvalStatusOutput, error) {
		return auditedCall(ctx, m.store, p, "approvals.get", "approval", in.ApprovalID, "", func() (approvalStatusOutput, error) {
			rec, err := m.store.GetApproval(ctx, in.ApprovalID, p.ID)
			if err != nil {
				return approvalStatusOutput{}, err
			}
			var decoded any
			if len(rec.ResultJSON) > 0 {
				_ = json.Unmarshal(rec.ResultJSON, &decoded)
			}
			return approvalStatusOutput{
				ApprovalID:     rec.ApprovalID,
				PrincipalID:    rec.PrincipalID,
				PrincipalLabel: rec.PrincipalLabel,
				Operation:      rec.Operation,
				ResourceType:   rec.ResourceType,
				ResourceID:     rec.ResourceID,
				Summary:        rec.Summary,
				State:          rec.State,
				Result:         decoded,
				ErrorMessage:   rec.ErrorMessage,
				CreatedAt:      rec.CreatedAt,
				ExpiresAt:      rec.ExpiresAt,
				DecidedAt:      rec.DecidedAt,
				ExecutedAt:     rec.ExecutedAt,
			}, nil
		})
	})

	// --- M3/M4: Execution, Sessions & Clarifications ---
	if p.Has(externalaccess.PermRunsCreate) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_start_run",
			Description: "Start a constrained durable run against an authorized agent or team in an authorized project.",
			Annotations: &mcp.ToolAnnotations{Title: "Start Durable Run", ReadOnlyHint: false, DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(true)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.StartRunInput) (*mcp.CallToolResult, control.RunSummary, error) {
			return auditedCall(ctx, m.store, p, "runs.start", "run", "", externalaccess.PermRunsCreate, func() (control.RunSummary, error) {
				if strings.TrimSpace(in.IdempotencyKey) == "" {
					return control.RunSummary{}, control.NewError(control.CodeInvalidRequest, "idempotency_key is required", nil)
				}
				if in.SessionID != "" {
					owned, err := m.store.PrincipalOwnsSession(ctx, p.ID, in.SessionID)
					if err != nil || !owned {
						return control.RunSummary{}, control.NewError(control.CodePermissionDenied, "session_id is not owned by this token", nil)
					}
				}
				norm, _ := json.Marshal(in)
				digest := externalaccess.RequestDigest(norm)
				if rec, err := m.store.LookupReceipt(ctx, p.ID, "runs.start", in.IdempotencyKey); err == nil && rec != nil {
					if rec.RequestDigest != digest {
						return control.RunSummary{}, control.NewError(control.CodeIdempotencyConflict, "idempotency_key already used with a different payload", nil)
					}
					var replayed control.RunSummary
					if json.Unmarshal(rec.ResponseJSON, &replayed) == nil {
						return replayed, nil
					}
				}
				if active, err := m.store.ActiveRunCount(ctx, p.ID); err == nil && active >= p.Grants.EffectiveMaxConcurrentRuns() {
					return control.RunSummary{}, control.NewError(control.CodeRateLimited, "max_concurrent_runs reached", nil)
				}
				grant := control.ExecutionGrant{
					PrincipalID:        p.ID,
					PrincipalLabel:     p.Label,
					GrantRevision:      p.GrantRevision,
					MaxSteps:           p.Grants.EffectiveMaxSteps(),
					AllowDelegation:    p.Grants.AllowDelegation,
					MaxDelegationDepth: p.Grants.EffectiveMaxDelegationDepth(),
				}
				res, err := m.svc.StartRun(ctx, grant, in, p.Grants.Agents, p.Grants.Teams, p.Grants.Projects)
				if err != nil {
					return control.RunSummary{}, err
				}
				_ = m.store.RecordRun(ctx, externalaccess.RunOwnership{
					RunID:         res.RunID,
					PrincipalID:   p.ID,
					PrincipalName: p.Label,
					TargetType:    res.TargetType,
					TargetName:    res.TargetName,
					SessionID:     res.SessionID,
					ProjectID:     res.ProjectID,
					GrantRevision: p.GrantRevision,
					Permissions:   p.Permissions,
					Grants:        p.Grants,
					Status:        res.Status,
				})
				if raw, err := json.Marshal(res); err == nil {
					_ = m.store.SaveReceipt(ctx, p.ID, "runs.start", in.IdempotencyKey, digest, raw)
				}
				return res, nil
			})
		})

		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_answer_clarification",
			Description: "Answer a pending clarification question on a run you own (security/command approvals remain desktop-only).",
			Annotations: &mcp.ToolAnnotations{Title: "Answer Clarification", ReadOnlyHint: false, DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.ClarificationAnswerInput) (*mcp.CallToolResult, map[string]any, error) {
			return auditedCall(ctx, m.store, p, "runs.clarification", "input_request", in.RequestID, externalaccess.PermRunsCreate, func() (map[string]any, error) {
				if err := m.store.ValidateAndClaimClarification(ctx, p.ID, in.RunID, in.RequestID); err != nil {
					return nil, err
				}
				if err := m.svc.AnswerClarification(ctx, in); err != nil {
					return nil, err
				}
				return map[string]any{"answered": true, "request_id": in.RequestID}, nil
			})
		})
	}

	if p.Has(externalaccess.PermRunsRead) {
		type listRunsInput struct {
			Limit int `json:"limit,omitempty" jsonschema:"Maximum number of runs to return (default 50)"`
		}
		type listRunsOutput struct {
			Runs []externalaccess.RunOwnership `json:"runs"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_list_runs",
			Description: "List durable runs owned by this token.",
			Annotations: &mcp.ToolAnnotations{Title: "List Runs", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in listRunsInput) (*mcp.CallToolResult, listRunsOutput, error) {
			return auditedCall(ctx, m.store, p, "runs.list", "run", "", externalaccess.PermRunsRead, func() (listRunsOutput, error) {
				runs, err := m.store.ListPrincipalRuns(ctx, p.ID, in.Limit)
				if err != nil {
					return listRunsOutput{}, err
				}
				return listRunsOutput{Runs: runs}, nil
			})
		})

		type runIDInput struct {
			RunID string `json:"run_id" jsonschema:"Durable run ID"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_get_run",
			Description: "Inspect the current state and terminal result of a run you own.",
			Annotations: &mcp.ToolAnnotations{Title: "Get Run", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in runIDInput) (*mcp.CallToolResult, control.RunSummary, error) {
			return auditedCall(ctx, m.store, p, "runs.get", "run", in.RunID, externalaccess.PermRunsRead, func() (control.RunSummary, error) {
				if _, err := m.store.GetRunOwner(ctx, p.ID, in.RunID); err != nil {
					return control.RunSummary{}, err
				}
				res, err := m.svc.GetRun(ctx, in.RunID)
				if err != nil {
					return control.RunSummary{}, err
				}
				_ = m.store.UpdateRunStatus(ctx, in.RunID, res.Status)
				return res, nil
			})
		})

		type listRunEventsInput struct {
			RunID    string `json:"run_id" jsonschema:"Durable run ID"`
			AfterSeq int64  `json:"after_sequence,omitempty" jsonschema:"Return events strictly after this sequence"`
			Limit    int    `json:"limit,omitempty" jsonschema:"Max events per page (default 50)"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_list_run_events",
			Description: "Retrieve paginated safe run events for a durable run you own.",
			Annotations: &mcp.ToolAnnotations{Title: "List Run Events", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in listRunEventsInput) (*mcp.CallToolResult, control.RunEventPage, error) {
			return auditedCall(ctx, m.store, p, "runs.events", "run", in.RunID, externalaccess.PermRunsRead, func() (control.RunEventPage, error) {
				if _, err := m.store.GetRunOwner(ctx, p.ID, in.RunID); err != nil {
					return control.RunEventPage{}, err
				}
				return m.svc.ListRunEvents(ctx, in.RunID, in.AfterSeq, in.Limit)
			})
		})

		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_wait_run",
			Description: "Wait boundedly for a durable run you own to complete, emitting MCP progress notifications when a progressToken is supplied.",
			Annotations: &mcp.ToolAnnotations{Title: "Wait for Run", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, req *mcp.CallToolRequest, in control.WaitRunInput) (*mcp.CallToolResult, control.RunSummary, error) {
			return auditedCall(ctx, m.store, p, "runs.wait", "run", in.RunID, externalaccess.PermRunsRead, func() (control.RunSummary, error) {
				if _, err := m.store.GetRunOwner(ctx, p.ID, in.RunID); err != nil {
					return control.RunSummary{}, err
				}
				timeout := 30 * time.Second
				if in.TimeoutSeconds > 0 && in.TimeoutSeconds <= 120 {
					timeout = time.Duration(in.TimeoutSeconds) * time.Second
				}
				deadline := time.Now().Add(timeout)
				ticker := time.NewTicker(250 * time.Millisecond)
				defer ticker.Stop()
				progressToken := req.Params.GetProgressToken()
				step := 0.0
				for {
					res, err := m.svc.GetRun(ctx, in.RunID)
					if err != nil {
						return control.RunSummary{}, err
					}
					_ = m.store.UpdateRunStatus(ctx, in.RunID, res.Status)
					stLower := strings.ToLower(res.Status)
					if stLower == "completed" || stLower == "failed" || stLower == "cancelled" || stLower == "canceled" || time.Now().After(deadline) {
						return res, nil
					}
					if progressToken != nil && req.Session != nil {
						step++
						_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
							ProgressToken: progressToken,
							Progress:      step,
							Message:       "Run status: " + res.Status,
						})
					}
					select {
					case <-ctx.Done():
						return res, ctx.Err()
					case <-ticker.C:
					}
				}
			})
		})
	}

	if p.Has(externalaccess.PermRunsCancel) {
		type cancelInput struct {
			RunID string `json:"run_id" jsonschema:"Durable run ID to cancel"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_cancel_run",
			Description: "Cancel an active durable run owned by this token.",
			Annotations: &mcp.ToolAnnotations{Title: "Cancel Run", ReadOnlyHint: false, DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in cancelInput) (*mcp.CallToolResult, map[string]any, error) {
			return auditedCall(ctx, m.store, p, "runs.cancel", "run", in.RunID, externalaccess.PermRunsCancel, func() (map[string]any, error) {
				if _, err := m.store.GetRunOwner(ctx, p.ID, in.RunID); err != nil {
					return nil, err
				}
				if err := m.svc.CancelRun(ctx, in.RunID); err != nil {
					return nil, err
				}
				_ = m.store.UpdateRunStatus(ctx, in.RunID, "cancelled")
				return map[string]any{"run_id": in.RunID, "status": "cancelled"}, nil
			})
		})
	}

	if p.Has(externalaccess.PermSessionsRead) {
		type listSessionsOut struct {
			Sessions []control.SessionSummary `json:"sessions"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_list_sessions",
			Description: "List chat sessions owned by this token.",
			Annotations: &mcp.ToolAnnotations{Title: "List Sessions", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, listSessionsOut, error) {
			return auditedCall(ctx, m.store, p, "sessions.list", "session", "", externalaccess.PermSessionsRead, func() (listSessionsOut, error) {
				runs, err := m.store.ListPrincipalRuns(ctx, p.ID, 100)
				if err != nil {
					return listSessionsOut{}, err
				}
				seen := map[string]struct{}{}
				var ids []string
				for _, run := range runs {
					if run.SessionID != "" {
						if _, dup := seen[run.SessionID]; !dup {
							seen[run.SessionID] = struct{}{}
							ids = append(ids, run.SessionID)
						}
					}
				}
				list, err := m.svc.ListSessions(ctx, ids)
				if err != nil {
					return listSessionsOut{}, err
				}
				return listSessionsOut{Sessions: list}, nil
			})
		})

		type getMessagesIn struct {
			SessionID string `json:"session_id" jsonschema:"Owned session ID"`
			Limit     int    `json:"limit,omitempty" jsonschema:"Max messages to return (default 50)"`
		}
		type getMessagesOut struct {
			SessionID string                   `json:"session_id"`
			Messages  []control.SessionMessage `json:"messages"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_get_messages",
			Description: "Read paginated messages from an externally owned session.",
			Annotations: &mcp.ToolAnnotations{Title: "Get Session Messages", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in getMessagesIn) (*mcp.CallToolResult, getMessagesOut, error) {
			return auditedCall(ctx, m.store, p, "sessions.messages", "session", in.SessionID, externalaccess.PermSessionsRead, func() (getMessagesOut, error) {
				owned, err := m.store.PrincipalOwnsSession(ctx, p.ID, in.SessionID)
				if err != nil || !owned {
					return getMessagesOut{}, control.NewError(control.CodeNotFound, "session not found", nil)
				}
				msgs, err := m.svc.GetMessages(ctx, in.SessionID, in.Limit)
				if err != nil {
					return getMessagesOut{}, err
				}
				return getMessagesOut{SessionID: in.SessionID, Messages: msgs}, nil
			})
		})
	}

	// --- M5: Teams & Workflows ---
	if p.Has(externalaccess.PermTeamsRead) {
		type teamsOut struct {
			Teams []control.TeamSummary `json:"teams"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_list_teams",
			Description: "List authorized Manifold agent teams.",
			Annotations: &mcp.ToolAnnotations{Title: "List Teams", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, teamsOut, error) {
			return auditedCall(ctx, m.store, p, "teams.list", "team", "", externalaccess.PermTeamsRead, func() (teamsOut, error) {
				list, err := m.svc.ListTeams(ctx, p.Grants.Teams)
				return teamsOut{Teams: list}, err
			})
		})
	}

	if p.Has(externalaccess.PermWorkflowsRead) {
		type workflowsOut struct {
			Workflows []control.WorkflowSummary `json:"workflows"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_list_workflows",
			Description: "List authorized WARPP workflows.",
			Annotations: &mcp.ToolAnnotations{Title: "List Workflows", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, workflowsOut, error) {
			return auditedCall(ctx, m.store, p, "workflows.list", "workflow", "", externalaccess.PermWorkflowsRead, func() (workflowsOut, error) {
				list, err := m.svc.ListWorkflows(ctx, p.Grants.Workflows)
				return workflowsOut{Workflows: list}, err
			})
		})
	}

	if p.Has(externalaccess.PermWorkflowsRun) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_run_workflow",
			Description: "Run an authorized WARPP workflow with an idempotency_key.",
			Annotations: &mcp.ToolAnnotations{Title: "Run Workflow", ReadOnlyHint: false, DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(true)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.RunWorkflowInput) (*mcp.CallToolResult, control.RunSummary, error) {
			return auditedCall(ctx, m.store, p, "workflows.run", "workflow", in.WorkflowID, externalaccess.PermWorkflowsRun, func() (control.RunSummary, error) {
				if strings.TrimSpace(in.IdempotencyKey) == "" {
					return control.RunSummary{}, control.NewError(control.CodeInvalidRequest, "idempotency_key is required", nil)
				}
				grant := control.ExecutionGrant{
					PrincipalID:        p.ID,
					PrincipalLabel:     p.Label,
					GrantRevision:      p.GrantRevision,
					MaxSteps:           p.Grants.EffectiveMaxSteps(),
					AllowDelegation:    p.Grants.AllowDelegation,
					MaxDelegationDepth: p.Grants.EffectiveMaxDelegationDepth(),
				}
				res, err := m.svc.RunWorkflow(ctx, grant, in, p.Grants.Workflows)
				if err != nil {
					return control.RunSummary{}, err
				}
				_ = m.store.RecordRun(ctx, externalaccess.RunOwnership{
					RunID:         res.RunID,
					PrincipalID:   p.ID,
					PrincipalName: p.Label,
					TargetType:    "workflow",
					TargetName:    in.WorkflowID,
					GrantRevision: p.GrantRevision,
					Permissions:   p.Permissions,
					Grants:        p.Grants,
					Status:        res.Status,
				})
				return res, nil
			})
		})
	}

	// --- M6: Settings Parity, Agents CRUD, Pulse, Memory, Project Files ---
	if p.Has(externalaccess.PermLoggingRead) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_get_logging",
			Description: "Read current revisioned logging level.",
			Annotations: &mcp.ToolAnnotations{Title: "Get Logging", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, control.LoggingState, error) {
			return auditedCall(ctx, m.store, p, "logging.get", "settings", "logging", externalaccess.PermLoggingRead, func() (control.LoggingState, error) {
				return m.svc.GetLogging(ctx)
			})
		})
	}
	if p.Has(externalaccess.PermLoggingWrite) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_update_logging",
			Description: "Update the live global log level with expected_revision and idempotency_key.",
			Annotations: &mcp.ToolAnnotations{Title: "Update Logging", ReadOnlyHint: false, DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.LoggingUpdateInput) (*mcp.CallToolResult, control.LoggingState, error) {
			return auditedCall(ctx, m.store, p, "logging.update", "settings", "logging", externalaccess.PermLoggingWrite, func() (control.LoggingState, error) {
				if strings.TrimSpace(in.IdempotencyKey) == "" {
					return control.LoggingState{}, control.NewError(control.CodeInvalidRequest, "idempotency_key is required", nil)
				}
				return m.svc.UpdateLogging(ctx, in)
			})
		})
	}

	if p.Has(externalaccess.PermExecutionRead) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_get_execution",
			Description: "Read revisioned execution limits and sandbox mode.",
			Annotations: &mcp.ToolAnnotations{Title: "Get Execution Settings", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, control.ExecutionSettingsState, error) {
			return auditedCall(ctx, m.store, p, "execution.get", "settings", "execution", externalaccess.PermExecutionRead, func() (control.ExecutionSettingsState, error) {
				return m.svc.GetExecution(ctx)
			})
		})
	}
	if p.Has(externalaccess.PermExecutionWrite) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_validate_execution",
			Description: "Validate candidate execution limits and sandbox mode with zero side effects.",
			Annotations: &mcp.ToolAnnotations{Title: "Validate Execution Settings", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.ExecutionSettingsUpdateInput) (*mcp.CallToolResult, control.PricingValidationResult, error) {
			return auditedCall(ctx, m.store, p, "execution.validate", "settings", "execution", externalaccess.PermExecutionWrite, func() (control.PricingValidationResult, error) {
				return m.svc.ValidateExecution(ctx, in), nil
			})
		})

		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_update_execution",
			Description: "Request an execution/sandbox update (queues an interactive desktop approval transaction).",
			Annotations: &mcp.ToolAnnotations{Title: "Update Execution Settings", ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.ExecutionSettingsUpdateInput) (*mcp.CallToolResult, ApprovalReceipt, error) {
			return auditedCall(ctx, m.store, p, "execution.update", "settings", "execution", externalaccess.PermExecutionWrite, func() (ApprovalReceipt, error) {
				if res := m.svc.ValidateExecution(ctx, in); !res.Valid {
					return ApprovalReceipt{}, control.NewError(control.CodeValidationFailed, res.Error, nil)
				}
				return m.queueMCPApproval(ctx, p, "execution.update", "settings", "execution",
					"Update execution settings (sandbox="+in.Sandbox+", max_steps="+strconv.Itoa(in.MaxSteps)+")",
					in.ExpectedRevision, in)
			})
		})
	}

	if p.Has(externalaccess.PermPromptsRead) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_get_prompts",
			Description: "Read built-in prompt override settings.",
			Annotations: &mcp.ToolAnnotations{Title: "Get Prompts", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, control.PromptsState, error) {
			return auditedCall(ctx, m.store, p, "prompts.get", "settings", "prompts", externalaccess.PermPromptsRead, func() (control.PromptsState, error) {
				return m.svc.GetPrompts(ctx)
			})
		})
	}
	if p.Has(externalaccess.PermPromptsWrite) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_update_prompts",
			Description: "Request a built-in prompt override update (queues an interactive desktop approval transaction).",
			Annotations: &mcp.ToolAnnotations{Title: "Update Prompts", ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.PromptsUpdateInput) (*mcp.CallToolResult, ApprovalReceipt, error) {
			return auditedCall(ctx, m.store, p, "prompts.update", "settings", "prompts", externalaccess.PermPromptsWrite, func() (ApprovalReceipt, error) {
				return m.queueMCPApproval(ctx, p, "prompts.update", "settings", "prompts", "Update built-in prompts", in.ExpectedRevision, in)
			})
		})
	}

	if p.Has(externalaccess.PermSettingsRead) {
		type domainIn struct {
			Domain string `json:"domain" jsonschema:"Settings domain: connections, embeddings, browser, speech, or memory"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_get_settings_domain",
			Description: "Read a redacted settings snapshot for connections, embeddings, browser, speech, or memory.",
			Annotations: &mcp.ToolAnnotations{Title: "Get Domain Settings", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in domainIn) (*mcp.CallToolResult, control.DomainSettingsState, error) {
			return auditedCall(ctx, m.store, p, "settings.domain.get", "settings", in.Domain, externalaccess.PermSettingsRead, func() (control.DomainSettingsState, error) {
				return m.svc.GetDomainSettings(ctx, in.Domain)
			})
		})
	}

	if p.Has(externalaccess.PermAgentsWrite) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_upsert_agent",
			Description: "Request creating or updating an agent definition (queues an interactive desktop approval transaction).",
			Annotations: &mcp.ToolAnnotations{Title: "Create or Update Agent", ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.AgentUpsertInput) (*mcp.CallToolResult, ApprovalReceipt, error) {
			return auditedCall(ctx, m.store, p, "agents.upsert", "agent", in.Name, externalaccess.PermAgentsWrite, func() (ApprovalReceipt, error) {
				return m.queueMCPApproval(ctx, p, "agents.upsert", "agent", in.Name, "Create or update agent "+in.Name, 0, in)
			})
		})
	}

	if p.Has(externalaccess.PermPulseRead) {
		type pulseOut struct {
			Tasks []control.PulseTaskSummary `json:"tasks"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_list_schedules",
			Description: "List scheduled Pulse tasks.",
			Annotations: &mcp.ToolAnnotations{Title: "List Pulse Schedules", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, pulseOut, error) {
			return auditedCall(ctx, m.store, p, "pulse.list", "pulse", "", externalaccess.PermPulseRead, func() (pulseOut, error) {
				list, err := m.svc.ListPulseTasks(ctx)
				return pulseOut{Tasks: list}, err
			})
		})
	}
	if p.Has(externalaccess.PermPulseWrite) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_upsert_schedule",
			Description: "Request creating or updating a scheduled Pulse task (queues a desktop approval transaction).",
			Annotations: &mcp.ToolAnnotations{Title: "Upsert Pulse Schedule", ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.PulseTaskUpsertInput) (*mcp.CallToolResult, ApprovalReceipt, error) {
			return auditedCall(ctx, m.store, p, "pulse.upsert", "pulse", in.Title, externalaccess.PermPulseWrite, func() (ApprovalReceipt, error) {
				return m.queueMCPApproval(ctx, p, "pulse.upsert", "pulse", in.Title, "Create or update Pulse schedule "+in.Title, 0, in)
			})
		})
	}

	if p.Has(externalaccess.PermMemoryRead) {
		type searchIn struct {
			Query string `json:"query,omitempty" jsonschema:"Optional search substring"`
			Limit int    `json:"limit,omitempty" jsonschema:"Max beliefs to return"`
		}
		type beliefsOut struct {
			Beliefs []control.BeliefSummary `json:"beliefs"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_search_memory",
			Description: "Search stored beliefs/memory records.",
			Annotations: &mcp.ToolAnnotations{Title: "Search Memory", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, beliefsOut, error) {
			return auditedCall(ctx, m.store, p, "memory.search", "memory", "", externalaccess.PermMemoryRead, func() (beliefsOut, error) {
				list, err := m.svc.SearchBeliefs(ctx, in.Query, in.Limit)
				return beliefsOut{Beliefs: list}, err
			})
		})
	}

	if p.Has(externalaccess.PermFilesRead) {
		type readFileIn struct {
			ProjectID string `json:"project_id" jsonschema:"Authorized project ID"`
			Path      string `json:"path" jsonschema:"Relative file path inside the project"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_read_project_file",
			Description: "Read a bounded UTF-8 file inside an authorized Manifold project.",
			Annotations: &mcp.ToolAnnotations{Title: "Read Project File", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in readFileIn) (*mcp.CallToolResult, control.ProjectFileContent, error) {
			return auditedCall(ctx, m.store, p, "files.read", "project", in.ProjectID, externalaccess.PermFilesRead, func() (control.ProjectFileContent, error) {
				return m.svc.ReadProjectFile(ctx, in.ProjectID, in.Path, p.Grants.Projects)
			})
		})
	}
	if p.Has(externalaccess.PermFilesWrite) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_undo_file_change",
			Description: "Atomically undo a project file edit after verifying expected_sha256.",
			Annotations: &mcp.ToolAnnotations{Title: "Guarded File Undo", ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.FileUndoInput) (*mcp.CallToolResult, control.FileUndoResult, error) {
			return auditedCall(ctx, m.store, p, "files.undo", "project", in.ProjectID, externalaccess.PermFilesWrite, func() (control.FileUndoResult, error) {
				return m.svc.UndoFileChange(ctx, in, p.Grants.Projects)
			})
		})
	}
	if p.Has(externalaccess.PermProjectsMount) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_request_mount",
			Description: "Request mounting a local host directory as a Manifold project (always requires desktop approval).",
			Annotations: &mcp.ToolAnnotations{Title: "Request Project Mount", ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.ProjectMountRequestInput) (*mcp.CallToolResult, ApprovalReceipt, error) {
			return auditedCall(ctx, m.store, p, "projects.mount", "project", in.Name, externalaccess.PermProjectsMount, func() (ApprovalReceipt, error) {
				return m.queueMCPApproval(ctx, p, "projects.mount", "project", in.Name, "Mount host folder "+in.RootPath+" as "+in.Name, 0, in)
			})
		})
	}

	// --- M7: Secrets, MCP Servers, Decisions, Observability, Computer Use, Relaunch ---
	if p.Has(externalaccess.PermSecretsReadMeta) {
		type secretsOut struct {
			Secrets  []control.SecretMetadata       `json:"secrets"`
			Bindings []externalaccess.SecretBinding `json:"bindings"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_list_secrets",
			Description: "List named secret metadata and approved destination bindings (never returns plaintext secret values).",
			Annotations: &mcp.ToolAnnotations{Title: "List Secrets Metadata", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, secretsOut, error) {
			return auditedCall(ctx, m.store, p, "secrets.list", "secret", "", externalaccess.PermSecretsReadMeta, func() (secretsOut, error) {
				list, err := m.svc.ListSecrets(ctx)
				if err != nil {
					return secretsOut{}, err
				}
				bindings, _ := m.store.ListSecretBindings(ctx)
				return secretsOut{Secrets: list, Bindings: bindings}, nil
			})
		})
	}
	if p.Has(externalaccess.PermSecretsWrite) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_upsert_secret",
			Description: "Request desktop approval to create or rotate a named secret (write-only; values are never returned).",
			Annotations: &mcp.ToolAnnotations{Title: "Upsert Secret", ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.SecretUpsertInput) (*mcp.CallToolResult, ApprovalReceipt, error) {
			return auditedCall(ctx, m.store, p, "secrets.upsert", "secret", in.Name, externalaccess.PermSecretsWrite, func() (ApprovalReceipt, error) {
				if strings.TrimSpace(in.Name) == "" || in.Value == "" {
					return ApprovalReceipt{}, control.NewError(control.CodeInvalidRequest, "name and value are required", nil)
				}
				return m.queueMCPApproval(ctx, p, "secrets.upsert", "secret", in.Name,
					"Create or rotate named secret "+in.Name, 0, in)
			})
		})
	}
	if p.Has(externalaccess.PermSecretsBind) {
		type bindIn struct {
			SecretName    string `json:"secret_name" jsonschema:"Existing named secret"`
			Purpose       string `json:"purpose" jsonschema:"Intended purpose (e.g. decisions, provider, mcp)"`
			AllowedOrigin string `json:"allowed_origin" jsonschema:"Canonical destination origin (https://host)"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_bind_secret_destination",
			Description: "Request desktop approval to bind an existing named secret to an allowed destination origin.",
			Annotations: &mcp.ToolAnnotations{Title: "Bind Secret Destination", ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in bindIn) (*mcp.CallToolResult, ApprovalReceipt, error) {
			return auditedCall(ctx, m.store, p, "secrets.bind", "secret", in.SecretName, externalaccess.PermSecretsBind, func() (ApprovalReceipt, error) {
				origin, err := externalaccess.CanonicalOrigin(in.AllowedOrigin)
				if err != nil {
					return ApprovalReceipt{}, err
				}
				in.AllowedOrigin = origin
				return m.queueMCPApproval(ctx, p, "secrets.bind", "secret", in.SecretName,
					"Authorize sending secret "+in.SecretName+" to "+origin+" ("+in.Purpose+")", 0, in)
			})
		})
	}

	if p.Has(externalaccess.PermMCPRead) {
		type mcpListOut struct {
			Servers []control.MCPServerMetadata `json:"servers"`
		}
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_list_mcp_servers",
			Description: "List redacted upstream MCP server definitions.",
			Annotations: &mcp.ToolAnnotations{Title: "List MCP Servers", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, mcpListOut, error) {
			return auditedCall(ctx, m.store, p, "mcp.list", "mcp_server", "", externalaccess.PermMCPRead, func() (mcpListOut, error) {
				list, err := m.svc.ListMCPServers(ctx)
				return mcpListOut{Servers: list}, err
			})
		})
	}
	if p.Has(externalaccess.PermMCPManage) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_validate_mcp_server_schema",
			Description: "Validate an upstream MCP server schema with zero network calls or local subprocess execution (blocks self-recursion).",
			Annotations: &mcp.ToolAnnotations{Title: "Validate MCP Server Schema", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.MCPServerUpsertInput) (*mcp.CallToolResult, control.MCPServerSchemaValidation, error) {
			return auditedCall(ctx, m.store, p, "mcp.validate_schema", "mcp_server", in.Name, externalaccess.PermMCPManage, func() (control.MCPServerSchemaValidation, error) {
				cfg, _ := m.store.GetConfig(ctx)
				if err := externalaccess.ValidateNotSelfMCP(in.URL, in.Command, in.Args, cfg.Port); err != nil {
					return control.MCPServerSchemaValidation{Valid: false, Error: err.Error()}, nil
				}
				return m.svc.ValidateMCPServerSchema(ctx, in), nil
			})
		})
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_upsert_mcp_server",
			Description: "Request adding or updating an upstream MCP server (always requires desktop approval; blocks self-recursion).",
			Annotations: &mcp.ToolAnnotations{Title: "Upsert MCP Server", ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in control.MCPServerUpsertInput) (*mcp.CallToolResult, ApprovalReceipt, error) {
			return auditedCall(ctx, m.store, p, "mcp.upsert", "mcp_server", in.Name, externalaccess.PermMCPManage, func() (ApprovalReceipt, error) {
				cfg, _ := m.store.GetConfig(ctx)
				if err := externalaccess.ValidateNotSelfMCP(in.URL, in.Command, in.Args, cfg.Port); err != nil {
					return ApprovalReceipt{}, err
				}
				if res := m.svc.ValidateMCPServerSchema(ctx, in); !res.Valid {
					return ApprovalReceipt{}, control.NewError(control.CodeValidationFailed, res.Error, nil)
				}
				return m.queueMCPApproval(ctx, p, "mcp.upsert", "mcp_server", in.Name, "Configure upstream MCP server "+in.Name, 0, in)
			})
		})
	}

	if p.Has(externalaccess.PermObservabilityRead) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_get_observability",
			Description: "Read redacted operational observability counts and health metadata.",
			Annotations: &mcp.ToolAnnotations{Title: "Get Observability Snapshot", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, control.ObservabilitySnapshot, error) {
			return auditedCall(ctx, m.store, p, "observability.snapshot", "observability", "", externalaccess.PermObservabilityRead, func() (control.ObservabilitySnapshot, error) {
				return m.svc.ObservabilitySnapshot(ctx)
			})
		})
	}

	if p.Has(externalaccess.PermComputerUseRead) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_get_computer_use",
			Description: "Read computer-use runtime settings (enabling computer use remains strictly desktop-only).",
			Annotations: &mcp.ToolAnnotations{Title: "Get Computer Use State", ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, control.ComputerUseRuntimeState, error) {
			return auditedCall(ctx, m.store, p, "computer_use.get", "settings", "computer_use", externalaccess.PermComputerUseRead, func() (control.ComputerUseRuntimeState, error) {
				return m.svc.ComputerUseState(ctx)
			})
		})
	}

	if p.Has(externalaccess.PermRelaunchRequest) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "manifold_request_relaunch",
			Description: "Request relaunching Manifold Desktop (always requires interactive desktop approval).",
			Annotations: &mcp.ToolAnnotations{Title: "Request Relaunch", ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, ApprovalReceipt, error) {
			return auditedCall(ctx, m.store, p, "relaunch.request", "system", "relaunch", externalaccess.PermRelaunchRequest, func() (ApprovalReceipt, error) {
				return m.queueMCPApproval(ctx, p, "relaunch.request", "system", "relaunch", "Relaunch Manifold Desktop", 0, map[string]any{})
			})
		})
	}
}

func (m *Manager) queueMCPApproval(
	ctx context.Context,
	p externalaccess.Principal,
	operation, resourceType, resourceID, summary string,
	expectedRev uint64,
	payload any,
) (ApprovalReceipt, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return ApprovalReceipt{}, control.NewError(control.CodeInvalidRequest, "invalid approval payload", err)
	}
	rec, err := m.store.CreateApproval(ctx, externalaccess.ApprovalRecord{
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
		return ApprovalReceipt{}, control.NewError(control.CodeServiceUnavailable, "could not create approval", err)
	}
	ttl := int(time.Until(rec.ExpiresAt).Seconds())
	if ttl < 1 {
		ttl = int(externalaccess.DefaultApprovalTTL.Seconds())
	}
	return ApprovalReceipt{
		Status:           "approval_required",
		ApprovalID:       rec.ApprovalID,
		ExpiresInSeconds: ttl,
		Operation:        operation,
		Summary:          summary,
	}, nil
}
