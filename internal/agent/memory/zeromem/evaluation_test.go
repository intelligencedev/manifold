package zeromem

import (
	"testing"
	"time"
)

func TestScoreEvaluationComputesRetrievalAndSemanticMetrics(t *testing.T) {
	t.Parallel()
	correct := true
	metrics := ScoreEvaluation([]EvaluationSample{
		{
			Expected: EvaluationExpectation{
				RequiredMainIDs: []string{"a"},
				SupportingIDs:   []string{"b"},
				ProhibitedIDs:   []string{"c"},
			},
			Result: QueryResult{
				CandidateTurnIDs: []string{"a", "b", "c"},
				Evidence:         []Evidence{{TurnID: "a"}, {TurnID: "b"}},
				Semantic: SemanticSelection{
					QuestionCount: 2,
					Duration:      12 * time.Millisecond,
					InputTokens:   4,
					OutputTokens:  3,
				},
				SemanticProfile: SemanticSelection{Duration: 4 * time.Millisecond},
				SnapshotFresh:   true,
			},
			AnswerCorrect: &correct,
		},
		{
			Expected: EvaluationExpectation{RequiredMainIDs: []string{"d"}},
			Result: QueryResult{
				CandidateTurnIDs: []string{"d"},
				Evidence:         []Evidence{{TurnID: "x"}},
				Semantic:         SemanticSelection{QuestionCount: 1, FallbackReason: "evaluation_error", Duration: 20 * time.Millisecond},
				SnapshotFresh:    false,
			},
		},
	})
	if metrics.Cases != 2 || metrics.CandidateRecall != 1 || metrics.EvidenceRecall != 0.5 || metrics.EvidencePrecision != 2.0/3.0 || metrics.IncorrectSuppressionRate != 0.5 {
		t.Fatalf("unexpected retrieval metrics: %+v", metrics)
	}
	if metrics.AnswerCorrectness != 1 || metrics.AnswerLabeledCases != 1 || metrics.SemanticFallbackRate != 0.5 || metrics.SemanticP95LatencyMs != 20 || metrics.InputTokens != 4 || metrics.OutputTokens != 3 || metrics.StaleSnapshotRate != 0.5 {
		t.Fatalf("unexpected semantic metrics: %+v", metrics)
	}
}

func TestScoreEvaluationHandlesEmptySamples(t *testing.T) {
	t.Parallel()
	if got := ScoreEvaluation(nil); got.Cases != 0 || got.CandidateRecall != 0 || got.SemanticP95LatencyMs != 0 {
		t.Fatalf("unexpected empty metrics: %+v", got)
	}
}
