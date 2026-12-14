package mass

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"manifold/internal/llm"
)

// ExportSchemaVersion identifies the SFT export format consumed by the
// out-of-band trainer (scripts/mass-train.sh).
const ExportSchemaVersion = "mass-sft-v1"

// TrainMessage is one rendered conversation message for SFT.
type TrainMessage struct {
	Role      string         `json:"role"`
	Content   string         `json:"content,omitempty"`
	ToolCalls []llm.ToolCall `json:"toolCalls,omitempty"`
	ToolID    string         `json:"toolId,omitempty"`
}

// Lineage traces an exported example back to its study, workflow, run, and
// judgment history.
type Lineage struct {
	StudyID      string `json:"studyId"`
	TaskID       string `json:"taskId"`
	Generation   int    `json:"generation"`
	WorkflowHash string `json:"workflowHash"`
	RunID        string `json:"runId"`
	TrajectoryID string `json:"trajectoryId"`
	Seed         int64  `json:"seed"`
	Rank         int    `json:"rank"`
	Split        string `json:"split"`
	Agent        string `json:"agent"`
}

// TrainExample is one SFT record: a conversation with an assistant-only loss
// mask, a sampling weight, and full lineage.
type TrainExample struct {
	Messages []TrainMessage `json:"messages"`
	Weight   float64        `json:"weight"`
	Role     string         `json:"role"` // "orchestrator" or a subagent role name
	LossMask []bool         `json:"loss_mask"`
	Lineage  Lineage        `json:"lineage"`
}

// ExportManifest describes one export bundle.
type ExportManifest struct {
	SchemaVersion string    `json:"schemaVersion"`
	StudyID       string    `json:"studyId"`
	TaskID        string    `json:"taskId"`
	Generation    int       `json:"generation"`
	WorkflowHash  string    `json:"workflowHash"`
	TrainExamples int       `json:"trainExamples"`
	ValExamples   int       `json:"valExamples"`
	TrainTokens   int       `json:"trainTokens"`
	ExportedAt    time.Time `json:"exportedAt"`
}

// RenderExamples converts one selected run into one example per conversation.
// The workflow appendix is stripped first, and only assistant messages carry
// loss. Missing run-level lineage falls back to the study's champion.
func RenderExamples(study Study, run RunRecord, split string) []TrainExample {
	stripped := StripRunWorkflow(run)
	if stripped.WorkflowHash == "" && study.Champion != nil {
		stripped.WorkflowHash, _ = WorkflowHash(*study.Champion)
	}
	if stripped.Trajectory.ID == "" {
		stripped.Trajectory.ID = stripped.ID
	}
	var examples []TrainExample
	for _, conv := range stripped.Trajectory.Conversations {
		messages := make([]TrainMessage, 0, len(conv.Messages))
		mask := make([]bool, 0, len(conv.Messages))
		for _, msg := range conv.Messages {
			messages = append(messages, TrainMessage{
				Role:      msg.Role,
				Content:   msg.Content,
				ToolCalls: msg.ToolCalls,
				ToolID:    msg.ToolID,
			})
			mask = append(mask, msg.Role == "assistant")
		}
		examples = append(examples, TrainExample{
			Messages: messages,
			Weight:   1.0,
			Role:     conv.Agent,
			LossMask: mask,
			Lineage: Lineage{
				StudyID:      study.ID,
				TaskID:       study.Task.ID,
				Generation:   study.Generation,
				WorkflowHash: stripped.WorkflowHash,
				RunID:        stripped.ID,
				TrajectoryID: stripped.Trajectory.ID,
				Seed:         stripped.Seed,
				Rank:         stripped.Rank,
				Split:        split,
				Agent:        conv.Agent,
			},
		})
	}
	return examples
}

// RenderSelection renders every selected run (train and val splits).
func RenderSelection(study Study, sel Selection) (train, val []TrainExample) {
	for _, run := range sel.Train {
		train = append(train, RenderExamples(study, run, "train")...)
	}
	for _, run := range sel.Val {
		val = append(val, RenderExamples(study, run, "val")...)
	}
	BalanceRoleWeights(train)
	BalanceRoleWeights(val)
	return train, val
}

// BalanceRoleWeights equalizes total weight between orchestrator and subagent
// examples so neither dominates the SFT mix (paper: balanced multi-agent
// trajectories).
func BalanceRoleWeights(examples []TrainExample) {
	groups := map[string]int{}
	total := len(examples)
	if total == 0 {
		return
	}
	for _, ex := range examples {
		group := "orchestrator"
		if ex.Role != "orchestrator" {
			group = "subagent"
		}
		groups[group]++
	}
	for i := range examples {
		group := "orchestrator"
		if examples[i].Role != "orchestrator" {
			group = "subagent"
		}
		if groups[group] > 0 {
			examples[i].Weight = float64(total) / (float64(len(groups)) * float64(groups[group]))
		}
	}
}

// ValidateTrainExample enforces the trainer's schema expectations: the mask
// covers every message, at least one assistant message carries loss, and the
// optimized workflow text never leaks into a training example.
func ValidateTrainExample(ex TrainExample) error {
	if len(ex.Messages) != len(ex.LossMask) {
		return fmt.Errorf("mass: example %s/%s: loss_mask length %d != messages %d",
			ex.Lineage.RunID, ex.Lineage.Agent, len(ex.LossMask), len(ex.Messages))
	}
	hasTarget := false
	for i, msg := range ex.Messages {
		if strings.Contains(msg.Content, WorkflowBeginMarker) {
			return fmt.Errorf("mass: example %s/%s: workflow text leaked into message %d",
				ex.Lineage.RunID, ex.Lineage.Agent, i)
		}
		if ex.LossMask[i] {
			if msg.Role != "assistant" {
				return fmt.Errorf("mass: example %s/%s: loss on non-assistant message %d",
					ex.Lineage.RunID, ex.Lineage.Agent, i)
			}
			hasTarget = true
		}
	}
	if !hasTarget {
		return fmt.Errorf("mass: example %s/%s: no assistant message carries loss",
			ex.Lineage.RunID, ex.Lineage.Agent)
	}
	if ex.Weight <= 0 {
		return fmt.Errorf("mass: example %s/%s: non-positive weight", ex.Lineage.RunID, ex.Lineage.Agent)
	}
	return nil
}

// WriteExport writes train.jsonl, val.jsonl, and manifest.json into dir and
// validates every example before it is written.
func WriteExport(dir string, study Study, train, val []TrainExample) (ExportManifest, error) {
	manifest := ExportManifest{
		SchemaVersion: ExportSchemaVersion,
		StudyID:       study.ID,
		TaskID:        study.Task.ID,
		Generation:    study.Generation,
		TrainExamples: len(train),
		ValExamples:   len(val),
		ExportedAt:    time.Now().UTC(),
	}
	if study.Champion != nil {
		hash, err := WorkflowHash(*study.Champion)
		if err != nil {
			return manifest, err
		}
		manifest.WorkflowHash = hash
	}
	for _, examples := range [][]TrainExample{train, val} {
		for _, ex := range examples {
			if err := ValidateTrainExample(ex); err != nil {
				return manifest, err
			}
		}
	}
	for _, ex := range train {
		manifest.TrainTokens += tokenCount(ex)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return manifest, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return manifest, err
	}
	if !info.IsDir() {
		return manifest, fmt.Errorf("mass: invalid export directory")
	}
	for split, examples := range map[string][]TrainExample{"train": train, "val": val} {
		if err := writeJSONL(filepath.Join(dir, split+".jsonl"), examples); err != nil {
			return manifest, err
		}
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return manifest, err
	}
	return manifest, writePrivateJSON(filepath.Join(dir, "manifest.json"), raw)
}

func writeJSONL(path string, examples []TrainExample) error {
	return replaceFile(path, func(file *os.File) error {
		writer := bufio.NewWriter(file)
		encoder := json.NewEncoder(writer)
		for _, ex := range examples {
			if err := encoder.Encode(ex); err != nil {
				return err
			}
		}
		return writer.Flush()
	})
}

// ReadJSONL loads exported examples, for trainer-side validation and tests.
func ReadJSONL(path string) ([]TrainExample, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var examples []TrainExample
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 1<<20), 1<<24)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ex TrainExample
		if err := json.Unmarshal([]byte(line), &ex); err != nil {
			return nil, fmt.Errorf("mass: malformed export line: %w", err)
		}
		examples = append(examples, ex)
	}
	return examples, scanner.Err()
}

func tokenCount(ex TrainExample) int {
	total := 0
	for _, msg := range ex.Messages {
		total += len(msg.Content)/4 + 1
	}
	return total
}
