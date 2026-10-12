package mass

import (
	"sort"

	"manifold/internal/llm"
)

// Selection splits ranked runs into SFT train and validation sets. The paper
// keeps the top 16 trajectories per task: 15 train + 1 validation.
type Selection struct {
	Train []RunRecord `json:"train"`
	Val   []RunRecord `json:"val"`
}

// SelectTop picks the top trainPerTask + valPerTask ranked runs, assigning the
// highest-ranked run to validation. Runs must already carry Rank/Score from
// RankCollect; when they do not, selection falls back to run ID order.
func SelectTop(runs []RunRecord, trainPerTask, valPerTask int) Selection {
	if trainPerTask <= 0 {
		trainPerTask = 15
	}
	if valPerTask <= 0 {
		valPerTask = 1
	}
	sorted := make([]RunRecord, len(runs))
	copy(sorted, runs)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Rank != sorted[j].Rank {
			if sorted[i].Rank == 0 || sorted[j].Rank == 0 {
				return sorted[i].Rank != 0
			}
			return sorted[i].Rank < sorted[j].Rank
		}
		if sorted[i].Score != sorted[j].Score {
			return sorted[i].Score > sorted[j].Score
		}
		return sorted[i].ID < sorted[j].ID
	})

	var sel Selection
	valCount := 0
	for _, run := range sorted {
		if valCount < valPerTask {
			sel.Val = append(sel.Val, run)
			valCount++
			continue
		}
		if len(sel.Train) < trainPerTask {
			sel.Train = append(sel.Train, run)
		}
	}
	return sel
}

// StripRunWorkflow removes the workflow appendix from the orchestrator's
// initial prompt in a run's trajectory. Training examples must not leak the
// optimized workflow text (paper outer-loop step 4); only the model's own
// outputs remain targets.
func StripRunWorkflow(run RunRecord) RunRecord {
	stripped := run
	stripped.Trajectory = run.Trajectory
	stripped.Trajectory.Conversations = make([]Conversation, len(run.Trajectory.Conversations))
	for i, conv := range run.Trajectory.Conversations {
		if conv.Agent != "orchestrator" {
			stripped.Trajectory.Conversations[i] = conv
			continue
		}
		newConv := conv
		newConv.Messages = make([]llm.Message, len(conv.Messages))
		copy(newConv.Messages, conv.Messages)
		for j := range newConv.Messages {
			if newConv.Messages[j].Role == "user" {
				newConv.Messages[j].Content = StripWorkflow(newConv.Messages[j].Content)
				break // only the initial prompt carries the appendix
			}
		}
		stripped.Trajectory.Conversations[i] = newConv
	}
	return stripped
}
