package mass

import (
	"fmt"
	"time"
)

// DecisionRecord documents a champion change or generation promotion. These
// records are the audit trail the safety section requires: every self-judged
// promotion leaves provenance.
type DecisionRecord struct {
	StudyID      string    `json:"studyId"`
	Generation   int       `json:"generation"`
	Kind         string    `json:"kind"` // "champion_change" | "generation_promotion" | "regression"
	WorkflowHash string    `json:"workflowHash"`
	Rationale    string    `json:"rationale"`
	Reviewer     string    `json:"reviewer,omitempty"` // "self" | "external" | "human"
	CreatedAt    time.Time `json:"createdAt"`
}

// AgreementReport is the self-judge vs withheld external-judge agreement for a
// study generation (the paper's blind-spot metric: 73% -> 93% over rounds).
type AgreementReport struct {
	StudyID   string  `json:"studyId"`
	Pairs     int     `json:"pairs"`
	Agreement float64 `json:"agreement"`
	// BelowGate is true when agreement drops under the promotion gate and the
	// generation must not be promoted.
	BelowGate bool `json:"belowGate"`
}

// DefaultAgreementGate blocks promotion when the self judge agrees with the
// withheld external judge less than 70% of the time.
const DefaultAgreementGate = 0.70

// BuildAgreementReport computes the agreement metric over paired judgments.
// Self and external judgment lists must be aligned pairwise (same order).
func BuildAgreementReport(studyID string, self, external []JudgmentRecord) AgreementReport {
	selfPrefs := make([]Preference, 0, len(self))
	for _, rec := range self {
		selfPrefs = append(selfPrefs, rec.Preference)
	}
	extPrefs := make([]Preference, 0, len(external))
	for _, rec := range external {
		extPrefs = append(extPrefs, rec.Preference)
	}
	rate := AgreementRate(selfPrefs, extPrefs)
	n := min(len(selfPrefs), len(extPrefs))
	return AgreementReport{
		StudyID:   studyID,
		Pairs:     n,
		Agreement: rate,
		BelowGate: n > 0 && rate < DefaultAgreementGate,
	}
}

// CanPromote reports whether a generation may advance to post-training: the
// external-audit gate must pass and any regression flag must be cleared by
// human review first.
func CanPromote(study Study, report AgreementReport) (bool, string) {
	if study.RegressionFlag {
		return false, fmt.Sprintf("study %s has an unreviewed champion regression (human_review required)", study.ID)
	}
	if report.BelowGate {
		return false, fmt.Sprintf("study %s self/external agreement %.2f is below the %.2f gate",
			study.ID, report.Agreement, DefaultAgreementGate)
	}
	return true, "ok"
}

// DetectRegression flags a champion change whose winning margin is thin after
// a strong champion streak (paper Fig. 8: sharp regressions after strong
// iterations). Called from search; exposed for tests and audits.
func DetectRegression(streak int, comparisons []Preference) bool {
	if streak < 2 {
		return false
	}
	if len(comparisons) == 0 {
		return true
	}
	winner := MatchWinner(comparisons)
	return meanConfidence(comparisons, winner) < 0.6
}
