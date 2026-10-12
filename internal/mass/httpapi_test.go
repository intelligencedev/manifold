package mass

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPICreateAndAdvanceStages(t *testing.T) {
	api := NewAPI(func(studyID string) (*Pipeline, error) {
		study := &Study{ID: studyID, Task: Task{ID: "t", Prompt: "p"}}
		champion := SeedWorkflow()
		study.Champion = &champion
		return NewPipeline(study, SearchDeps{
			Executor:  &fakeExecutor{quality: map[string]int{"Solve the task and produce a report.": 1}, tokens: 1},
			Evaluator: &qualityEvaluator{quality: map[string]int{"Solve the task and produce a report.": 1}},
			Optimizer: &scriptedOptimizer{},
			Store:     NewMemoryStore(),
		}, PipelineConfig{
			Search:  SearchConfig{MaxIterations: 1, ComparisonsPerMatch: 1, FixedReferenceMode: false},
			Collect: CollectConfig{SeedsPerTask: 3, MaxConcurrency: 1},
			Select:  SelectConfig{TrainPerTask: 2, ValPerTask: 1},
		}), nil
	})
	server := httptest.NewServer(api.Handler())
	defer server.Close()

	// Create a study.
	resp, err := server.Client().Post(server.URL+"/api/mass/studies", "application/json",
		strings.NewReader(`{"id":"s1","task":{"id":"t","prompt":"p"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 201 {
		t.Fatalf("create status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Advance through the outer-loop stages.
	for _, phase := range []string{"search", "collect", "rank", "select", "render"} {
		resp, err := server.Client().Post(server.URL+"/api/mass/studies/s1/advance?phase="+phase, "application/json", nil)
		if err != nil {
			t.Fatalf("advance %s: %v", phase, err)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("advance %s status = %d", phase, resp.StatusCode)
		}
		resp.Body.Close()
	}

	// Study read reflects the search state.
	resp, err = server.Client().Get(server.URL + "/api/mass/studies/s1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var study Study
	if err := json.NewDecoder(resp.Body).Decode(&study); err != nil {
		t.Fatal(err)
	}
	if study.ID != "s1" || study.Champion == nil {
		t.Errorf("study = %+v", study)
	}
	if study.Iteration != 1 {
		t.Errorf("iteration = %d, want 1", study.Iteration)
	}
}

func TestAPIRejectsBadRequests(t *testing.T) {
	api := NewAPI(nil)
	server := httptest.NewServer(api.Handler())
	defer server.Close()

	resp, err := server.Client().Post(server.URL+"/api/mass/studies", "application/json",
		strings.NewReader(`{"id":"","task":{"prompt":""}}`))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 400 {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()

	resp, err = server.Client().Get(server.URL + "/api/mass/studies/ghost")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 404 {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
}
