package zeromem

import "sort"

// EvaluationExpectation contains labels for one held-out retrieval case.
// RequiredMainIDs are the facts the answer must be able to use; supporting IDs
// are useful context, while prohibited IDs should not be selected as evidence.
type EvaluationExpectation struct {
	RequiredMainIDs []string
	SupportingIDs   []string
	ProhibitedIDs   []string
}

// EvaluationSample joins a labeled case with one observed query result. An
// answer label is optional because retrieval quality can be measured before a
// fixed answering model is available.
type EvaluationSample struct {
	Expected      EvaluationExpectation
	Result        QueryResult
	AnswerCorrect *bool
}

// EvaluationMetrics are offline, provider-independent metrics for comparing
// baseline, reranking, and recorded-judgment runs on the same corpus.
type EvaluationMetrics struct {
	Cases                    int
	CandidateRecall          float64
	EvidencePrecision        float64
	EvidenceRecall           float64
	IncorrectSuppressionRate float64
	AnswerCorrectness        float64
	AnswerLabeledCases       int
	SemanticFallbackRate     float64
	SemanticP95LatencyMs     int64
	InputTokens              int
	OutputTokens             int
	StaleSnapshotRate        float64
}

// ScoreEvaluation computes aggregate metrics without making network calls or
// treating model confidence as factual correctness. The caller can run it for
// baseline and each semantic pipeline variant using the same labels.
func ScoreEvaluation(samples []EvaluationSample) EvaluationMetrics {
	metrics := EvaluationMetrics{Cases: len(samples)}
	if len(samples) == 0 {
		return metrics
	}
	var requiredTotal, candidateHits, evidenceHits, relevantEvidence, evidenceTotal int
	var semanticAttempts, semanticFallbacks, staleSnapshots int
	latencies := make([]int64, 0, len(samples))
	answerCorrect, answerLabeled := 0, 0
	for _, sample := range samples {
		required := stringSet(sample.Expected.RequiredMainIDs)
		relevant := stringSet(append(append([]string(nil), sample.Expected.RequiredMainIDs...), sample.Expected.SupportingIDs...))
		candidateIDs := stringSet(sample.Result.CandidateTurnIDs)
		evidenceIDs := make([]string, 0, len(sample.Result.Evidence))
		for _, evidence := range sample.Result.Evidence {
			evidenceIDs = append(evidenceIDs, evidence.TurnID)
		}
		evidenceSet := stringSet(evidenceIDs)
		requiredTotal += len(required)
		for id := range required {
			if candidateIDs[id] {
				candidateHits++
			}
			if evidenceSet[id] {
				evidenceHits++
			}
		}
		for id := range evidenceSet {
			if relevant[id] {
				relevantEvidence++
			}
		}
		evidenceTotal += len(evidenceIDs)
		if sample.Result.Semantic.QuestionCount > 0 || sample.Result.Semantic.Applied || sample.Result.Semantic.FallbackReason != "disabled" {
			semanticAttempts++
			if sample.Result.Semantic.FallbackReason != "" && sample.Result.Semantic.FallbackReason != "disabled" {
				semanticFallbacks++
			}
			latencies = append(latencies, (sample.Result.Semantic.Duration + sample.Result.SemanticProfile.Duration).Milliseconds())
			metrics.InputTokens += sample.Result.Semantic.InputTokens + sample.Result.SemanticProfile.InputTokens
			metrics.OutputTokens += sample.Result.Semantic.OutputTokens + sample.Result.SemanticProfile.OutputTokens
		}
		if !sample.Result.SnapshotFresh {
			staleSnapshots++
		}
		if sample.AnswerCorrect != nil {
			answerLabeled++
			if *sample.AnswerCorrect {
				answerCorrect++
			}
		}
	}
	metrics.CandidateRecall = ratio(candidateHits, requiredTotal)
	metrics.EvidenceRecall = ratio(evidenceHits, requiredTotal)
	metrics.EvidencePrecision = ratio(relevantEvidence, evidenceTotal)
	metrics.IncorrectSuppressionRate = ratio(requiredTotal-evidenceHits, requiredTotal)
	metrics.AnswerLabeledCases = answerLabeled
	metrics.AnswerCorrectness = ratio(answerCorrect, answerLabeled)
	metrics.SemanticFallbackRate = ratio(semanticFallbacks, semanticAttempts)
	metrics.SemanticP95LatencyMs = percentile95(latencies)
	metrics.StaleSnapshotRate = ratio(staleSnapshots, len(samples))
	return metrics
}

func stringSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		if value != "" {
			set[value] = true
		}
	}
	return set
}

func ratio(numerator, denominator int) float64 {
	if denominator == 0 {
		return 0
	}
	return float64(numerator) / float64(denominator)
}

func percentile95(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	index := (95*len(sorted)+99)/100 - 1
	if index < 0 {
		index = 0
	}
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return sorted[index]
}
