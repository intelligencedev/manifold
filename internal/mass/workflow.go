package mass

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// Workflow markers delimit the workflow-as-prompt appendix. Training-time
// stripping (paper outer-loop step 4) removes exactly this block from the
// orchestrator's initial prompt.
const (
	WorkflowBeginMarker = "[MASS-WORKFLOW"
	WorkflowEndMarker   = "[END-MASS-WORKFLOW]"
)

// RenderWorkflowText renders the workflow as a prompt appendix for the task.
// The text is appended to the task prompt so the orchestrator executes the
// team plan; hops may revisit roles, so this is prose, not a DAG.
func RenderWorkflowText(spec WorkflowSpec, taskPrompt string) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(taskPrompt))
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "%s v%d]\n", WorkflowBeginMarker, max(spec.Version, 1))
	b.WriteString("Team workflow — follow this plan exactly.\n\n")
	for _, role := range spec.Roles {
		fmt.Fprintf(&b, "## Role: %s\n", role.Name)
		if strings.TrimSpace(role.Responsibility) != "" {
			fmt.Fprintf(&b, "Responsibility: %s\n", strings.TrimSpace(role.Responsibility))
		}
		fmt.Fprintf(&b, "Instruction: %s\n", strings.TrimSpace(role.Instruction))
		for _, check := range role.Contracts {
			kind := string(check.Kind)
			if kind == "" {
				kind = string(ContractBool)
			}
			req := "required"
			if !check.Required {
				req = "optional"
			}
			desc := strings.TrimSpace(check.Description)
			if desc != "" {
				desc = ": " + desc
			}
			fmt.Fprintf(&b, "Contract: %s (%s, %s)%s\n", check.Name, kind, req, desc)
		}
		b.WriteString("\n")
	}
	if len(spec.Hops) > 0 {
		b.WriteString("## Hop order (call order, revisits allowed)\n")
		for i, hop := range spec.Hops {
			note := ""
			if strings.TrimSpace(hop.Note) != "" {
				note = " — " + strings.TrimSpace(hop.Note)
			}
			fmt.Fprintf(&b, "%d. %s -> %s%s\n", i+1, hop.From, hop.To, note)
		}
		b.WriteString("\n")
	}
	if strings.TrimSpace(spec.Notes) != "" {
		fmt.Fprintf(&b, "## Notes\n%s\n\n", strings.TrimSpace(spec.Notes))
	}
	b.WriteString("Every subagent must submit all required contract checks via its submit tool.\n")
	b.WriteString(WorkflowEndMarker)
	return b.String()
}

// StripWorkflow removes the workflow appendix from a rendered initial prompt.
// Selected training examples must not leak the optimized workflow text back
// into the model's context (paper outer-loop step 4).
func StripWorkflow(prompt string) string {
	start := strings.Index(prompt, WorkflowBeginMarker)
	if start < 0 {
		return prompt
	}
	end := strings.Index(prompt[start:], WorkflowEndMarker)
	if end < 0 {
		return strings.TrimRight(prompt[:start], "\n ")
	}
	rest := prompt[start+end+len(WorkflowEndMarker):]
	head := strings.TrimRight(prompt[:start], "\n ")
	rest = strings.TrimLeft(rest, "\n")
	if head == "" {
		return rest
	}
	if rest == "" {
		return head
	}
	return head + "\n\n" + rest
}

// CanonicalJSON returns the deterministic JSON encoding of a workflow spec,
// suitable for hashing and version comparison.
func CanonicalJSON(spec WorkflowSpec) ([]byte, error) {
	return json.Marshal(spec)
}

// WorkflowHash is a stable content hash of a workflow spec.
func WorkflowHash(spec WorkflowSpec) (string, error) {
	raw, err := CanonicalJSON(spec)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Diagnostic codes emitted by workflow validation.
const (
	CodeWorkflowNoRoles      = "workflow.roles.empty"
	CodeWorkflowRoleEmpty    = "workflow.role.name"
	CodeWorkflowRoleDup      = "workflow.role.duplicate"
	CodeWorkflowInstruction  = "workflow.role.instruction"
	CodeWorkflowContractName = "workflow.contract.name"
	CodeWorkflowContractKind = "workflow.contract.kind"
	CodeWorkflowContractDup  = "workflow.contract.duplicate"
	CodeWorkflowHopEndpoint  = "workflow.hop.endpoint"
	CodeWorkflowHopOrder     = "workflow.hop.order"
)

// ValidateWorkflow checks a spec for structural problems before it enters the
// loop. Warnings (for example an empty hop list) never block a candidate.
func ValidateWorkflow(spec WorkflowSpec) []Diagnostic {
	var diags []Diagnostic
	if len(spec.Roles) == 0 {
		return append(diags, errf(CodeWorkflowNoRoles, "roles", "workflow needs at least one role"))
	}
	seen := map[string]bool{}
	for i, role := range spec.Roles {
		path := fmt.Sprintf("roles[%d]", i)
		name := strings.TrimSpace(role.Name)
		if name == "" {
			diags = append(diags, errf(CodeWorkflowRoleEmpty, path, "role name must not be empty"))
		} else if seen[name] {
			diags = append(diags, errf(CodeWorkflowRoleDup, path, "duplicate role %q", name))
		}
		seen[name] = true
		if strings.TrimSpace(role.Instruction) == "" {
			diags = append(diags, errf(CodeWorkflowInstruction, path, "role %q has an empty instruction", name))
		}
		checks := map[string]bool{}
		for j, check := range role.Contracts {
			cpath := fmt.Sprintf("%s.contracts[%d]", path, j)
			if strings.TrimSpace(check.Name) == "" {
				diags = append(diags, errf(CodeWorkflowContractName, cpath, "contract name must not be empty"))
			} else if checks[check.Name] {
				diags = append(diags, errf(CodeWorkflowContractDup, cpath, "duplicate contract %q on role %q", check.Name, name))
			}
			checks[check.Name] = true
			switch check.Kind {
			case ContractBool, ContractJSON, ContractFile, "":
			default:
				diags = append(diags, errf(CodeWorkflowContractKind, cpath,
					"contract %q has unknown kind %q (want bool, json, or file)", check.Name, check.Kind))
			}
		}
	}
	for i, hop := range spec.Hops {
		path := fmt.Sprintf("hops[%d]", i)
		if !isHopEndpoint(hop.From, seen) {
			diags = append(diags, errf(CodeWorkflowHopEndpoint, path, "hop.From %q is neither a role nor \"orchestrator\"", hop.From))
		}
		if !isHopEndpoint(hop.To, seen) {
			diags = append(diags, errf(CodeWorkflowHopEndpoint, path, "hop.To %q is neither a role nor \"orchestrator\"", hop.To))
		}
		if i > 0 && spec.Hops[i-1].To != hop.From {
			diags = append(diags, warnf(CodeWorkflowHopOrder, path,
				"hop starts at %q but the previous hop ends at %q (cyclic revisits are fine; the chain should still connect)",
				hop.From, spec.Hops[i-1].To))
		}
	}
	if len(spec.Hops) == 0 {
		diags = append(diags, warnf(CodeWorkflowHopOrder, "hops", "workflow has no hop schedule; the orchestrator will improvise call order"))
	}
	return diags
}

// ExpectedHopSequence returns the role-call order a run should follow
// (hop.To values excluding orchestrator returns).
func ExpectedHopSequence(spec WorkflowSpec) []string {
	var seq []string
	for _, hop := range spec.Hops {
		if hop.To != "orchestrator" {
			seq = append(seq, hop.To)
		}
	}
	return seq
}

func isHopEndpoint(name string, roles map[string]bool) bool {
	return name == "orchestrator" || roles[name]
}
