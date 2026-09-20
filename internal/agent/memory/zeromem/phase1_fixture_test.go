package zeromem

import (
	"encoding/json"
	"os"
	"testing"
)

type phase1Fixture struct {
	ID    string `json:"id"`
	Split string `json:"split"`
	Query string `json:"query"`
	Turns []struct {
		ID      string `json:"id"`
		Session string `json:"session"`
		Speaker string `json:"speaker"`
		Text    string `json:"text"`
		TS      int64  `json:"ts"`
	} `json:"turns"`
	RequiredMainIDs []string `json:"required_main_ids"`
	SupportingIDs   []string `json:"supporting_ids"`
	ProhibitedIDs   []string `json:"prohibited_ids"`
	ExpectedFacts   []string `json:"expected_facts"`
	Insufficient    bool     `json:"insufficient"`
}

type phase1EvalManifest struct {
	Version              string  `json:"version"`
	CasesFile            string  `json:"cases_file"`
	CalibrationSplit     string  `json:"calibration_split"`
	HeldoutSplit         string  `json:"heldout_split"`
	QuestionVersion      string  `json:"question_version"`
	ThresholdProfile     string  `json:"threshold_profile"`
	MinConfidence        float64 `json:"min_confidence"`
	CorrectionConfidence float64 `json:"correction_confidence"`
	CandidateLimit       int     `json:"candidate_limit"`
	MaxPairs             int     `json:"max_pairs"`
	MaxQuestions         int     `json:"max_questions"`
	MetricsStatus        string  `json:"metrics_status"`
}

func TestPhase1FixtureCorpusIsLabeledAndSplit(t *testing.T) {
	data, err := os.ReadFile("testdata/phase1_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []phase1Fixture
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 8 {
		t.Fatalf("expected a useful Phase 1 corpus, got %d cases", len(cases))
	}
	seenCases := map[string]bool{}
	splits := map[string]int{}
	for _, fixture := range cases {
		if fixture.ID == "" || seenCases[fixture.ID] || fixture.Query == "" || len(fixture.Turns) == 0 {
			t.Fatalf("invalid fixture identity or query: %+v", fixture)
		}
		seenCases[fixture.ID] = true
		splits[fixture.Split]++
		turns := map[string]bool{}
		for _, turn := range fixture.Turns {
			if turn.ID == "" || turn.Session == "" || turn.Text == "" {
				t.Fatalf("invalid turn in %s: %+v", fixture.ID, turn)
			}
			turns[turn.ID] = true
		}
		for _, id := range append(append(append([]string{}, fixture.RequiredMainIDs...), fixture.SupportingIDs...), fixture.ProhibitedIDs...) {
			if !turns[id] {
				t.Fatalf("fixture %s references unknown turn %q", fixture.ID, id)
			}
		}
	}
	if splits["calibration"] == 0 || splits["heldout"] == 0 {
		t.Fatalf("expected calibration and heldout splits, got %+v", splits)
	}
}

func TestPhase1EvaluationManifestMatchesSelectorBounds(t *testing.T) {
	data, err := os.ReadFile("testdata/phase1_eval_manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest phase1EvalManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version == "" || manifest.CasesFile != "phase1_cases.json" || manifest.CalibrationSplit != "calibration" || manifest.HeldoutSplit != "heldout" {
		t.Fatalf("invalid evaluation manifest: %+v", manifest)
	}
	defaults := DefaultConfig().Semantic
	if manifest.QuestionVersion != defaults.QuestionVersion || manifest.ThresholdProfile != defaults.ThresholdProfile || manifest.CandidateLimit != defaults.CandidateLimit || manifest.MaxPairs != defaults.MaxPairs || manifest.MaxQuestions != defaults.MaxQuestions || manifest.MinConfidence != defaults.MinConfidence || manifest.CorrectionConfidence != defaults.CorrectionConfidence {
		t.Fatalf("manifest does not match selector defaults: manifest=%+v defaults=%+v", manifest, defaults)
	}
	if manifest.MetricsStatus != "pending_live_evaluation" {
		t.Fatalf("live metrics must not be represented as measured: %q", manifest.MetricsStatus)
	}
}
