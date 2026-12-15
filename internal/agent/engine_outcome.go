package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"manifold/internal/agent/memory"
	"manifold/internal/llm"
	"strings"
	"sync"
	"time"
)

type checkLogKey struct{}
type runCheckLog struct {
	mu     sync.Mutex
	checks []memory.CheckEvidence
}

func runChecks(ctx context.Context) []memory.CheckEvidence {
	l, _ := ctx.Value(checkLogKey{}).(*runCheckLog)
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]memory.CheckEvidence(nil), l.checks...)
}
func recordToolChecks(ctx context.Context, project string, tc llm.ToolCall, payload []byte) {
	l, _ := ctx.Value(checkLogKey{}).(*runCheckLog)
	if l == nil || tc.ID == "" {
		return
	}
	var checks []memory.CheckEvidence
	switch tc.Name {
	case "run_cli":
		var args struct {
			Command string
			Args    []string
			Stdin   string
		}
		var result struct {
			OK       *bool
			ExitCode *int `json:"exit_code"`
			Error    string
		}
		if json.Unmarshal(tc.Args, &args) != nil || args.Stdin != "" || json.Unmarshal(payload, &result) != nil || result.OK == nil || result.ExitCode == nil || result.Error != "" {
			return
		}
		target := strings.Join(append([]string{args.Command}, args.Args...), " ")
		if args.Command != "go" && args.Command != "make" || len(args.Args) == 0 || len(args.Args) > 2 || strings.Contains(args.Args[0], " ") {
			return
		}
		switch target {
		case "go build ./...", "go test ./...", "make build", "make test":
		default:
			return
		}
		checks = append(checks, memory.CheckEvidence{Target: target, Passed: *result.OK && *result.ExitCode == 0})
	// The Code QA tools were removed. This gate-result format is kept for
	// memory evidence and any tool that reports it under the same name.
	case "code_qa_run":
		var result struct {
			Status, Repository string
			ProjectID          string `json:"project_id"`
			Gates              []struct {
				Name, Ref, Revision string
				OK                  *bool
				Skipped             bool
			}
		}
		if json.Unmarshal(payload, &result) != nil || result.Status != "completed" {
			return
		}
		for _, g := range result.Gates {
			if !g.Skipped && g.OK != nil && g.Name != "" {
				check := memory.CheckEvidence{Target: g.Name, Ref: g.Ref, Passed: *g.OK}
				if project != "" && result.ProjectID == project {
					check.Repository = result.Repository
					check.Revision = g.Revision
				}
				checks = append(checks, check)
			}
		}
	default:
		return
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range checks {
		if len(l.checks) >= 64 {
			return
		}
		c.Tool = tc.Name
		c.CallID = tc.ID
		c.Project = project
		c.Digest = digest
		c.ObservedAt = time.Now().UTC()
		duplicate := false
		for _, old := range l.checks {
			if old.CallID == c.CallID && old.Target == c.Target && old.Ref == c.Ref {
				duplicate = true
				break
			}
		}
		if !duplicate {
			l.checks = append(l.checks, c)
		}
	}
}

func (e *Engine) recordUserObservation(input string, history []llm.Message) {
	if e.DisableMemory || e.DisableEvolvingMemory || e.EvolvingMemory == nil || len(history) == 0 {
		return
	}
	previous := history[len(history)-1]
	if previous.Role != "assistant" || len(previous.ToolCalls) > 0 || previous.StoredMessageID == "" {
		return
	}
	e.EvolvingMemory.RecordUserObservation(e.OutcomeSource, previous.StoredMessageID, input)
}
