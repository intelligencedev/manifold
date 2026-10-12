// Command mass is the headless CLI over internal/mass, mirroring the
// stage-separated reference pipeline:
//
//	mass plan    - dry-run cost estimate (required before search)
//	mass search  - inner loop: execute -> evaluate -> revise
//	mass collect - champion x seeds rollouts
//	mass rank    - pairwise self-judge + Bradley-Terry scores
//	mass select  - top 15 train + 1 val, workflow text stripped
//	mass render  - assistant-masked training examples
//	mass export  - train.jsonl / val.jsonl / manifest.json
//	mass report  - observability summary (win rates, agreement, tokens)
//	mass rollout - external-judge win rate of a generation vs a baseline
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"manifold/internal/config"
	"manifold/internal/llm/openai"
	"manifold/internal/mass"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	ctx := context.Background()
	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "plan":
		runStage(ctx, args, func(p *mass.Pipeline) (any, error) { return p.Plan() })
	case "search":
		runStage(ctx, args, func(p *mass.Pipeline) (any, error) {
			return p.SearchStage(ctx, *p.Study.Champion)
		})
	case "collect":
		runStage(ctx, args, func(p *mass.Pipeline) (any, error) { return p.CollectStage(ctx) })
	case "rank":
		runStage(ctx, args, func(p *mass.Pipeline) (any, error) { return p.RankStage(ctx) })
	case "select":
		runStage(ctx, args, func(p *mass.Pipeline) (any, error) { return p.SelectStage(), nil })
	case "render":
		runStage(ctx, args, func(p *mass.Pipeline) (any, error) {
			train, val := p.RenderStage()
			return map[string]any{"train": len(train), "val": len(val)}, nil
		})
	case "export":
		fs := flag.NewFlagSet(cmd, flag.ExitOnError)
		outDir := fs.String("out", "mass-export", "export directory")
		f := parseCommon(fs, args)
		out := *outDir
		p, err := buildPipeline(f)
		if err != nil {
			fatal(err)
		}
		p.SelectStage()
		result, err := p.ExportStage(out)
		if err != nil {
			fatal(err)
		}
		emit(result)
	case "report":
		runStage(ctx, args, func(p *mass.Pipeline) (any, error) { return p.Report(), nil })
	case "rollout":
		runRollout(ctx, args)
	default:
		usage()
		os.Exit(2)
	}
}

// commonFlags are shared by every stage command.
type commonFlags struct {
	studyDir string
	studyID  string
	task     string
	taskID   string
	model    string
	baseURL  string
	apiKey   string
}

func parseCommon(fs *flag.FlagSet, args []string) commonFlags {
	var f commonFlags
	fs.StringVar(&f.studyDir, "study-dir", "mass-study", "study state directory")
	fs.StringVar(&f.studyID, "study", "study-1", "study id")
	fs.StringVar(&f.task, "task", "", "task prompt")
	fs.StringVar(&f.taskID, "task-id", "task-1", "task id")
	fs.StringVar(&f.model, "model", os.Getenv("MASS_MODEL"), "model for all loop roles")
	fs.StringVar(&f.baseURL, "base-url", os.Getenv("OPENAI_BASE_URL"), "OpenAI-compatible base URL")
	fs.StringVar(&f.apiKey, "api-key", os.Getenv("OPENAI_API_KEY"), "API key")
	_ = fs.Parse(args)
	return f
}

// buildPipeline wires a file-backed store and OpenAI-compatible providers.
func buildPipeline(f commonFlags) (*mass.Pipeline, error) {
	store := mass.NewFileStore(f.studyDir)
	study, err := store.LoadStudy(context.Background(), f.studyID)
	if err != nil {
		task := f.task
		if task == "" {
			return nil, fmt.Errorf("mass: new study needs -task; study %q not found", f.studyID)
		}
		study = mass.Study{
			ID:         f.studyID,
			Task:       mass.Task{ID: f.taskID, Prompt: task},
			Generation: 0,
			Models: mass.ModelRoles{
				Executor:  mass.ModelBinding{Model: f.model},
				Optimizer: mass.ModelBinding{Model: f.model},
				Evaluator: mass.ModelBinding{Model: f.model},
			},
			CreatedAt: time.Now().UTC(),
			UpdatedAt: time.Now().UTC(),
		}
		// Seed the champion with a minimal one-role workflow if absent.
		champion := minimalWorkflow()
		study.Champion = &champion
		if err := store.SaveStudy(context.Background(), study); err != nil {
			return nil, err
		}
	}

	provider := openai.New(config.OpenAIConfig{
		APIKey:  f.apiKey,
		BaseURL: f.baseURL,
		Model:   f.model,
		API:     "completions",
	}, nil)
	runner := &mass.ProviderRunner{Provider: provider, Model: f.model}
	deps := mass.SearchDeps{
		Executor:  &mass.TeamExecutor{Runner: runner},
		Evaluator: &mass.ChatEvaluator{Provider: provider, Model: f.model},
		Optimizer: &mass.LLMOptimizer{Provider: provider, Model: f.model},
		Store:     store,
		Audit:     mass.StoreAudit{Store: store},
	}
	return mass.NewPipeline(&study, deps, mass.DefaultPipelineConfig()), nil
}

func runStage(ctx context.Context, args []string, stage func(*mass.Pipeline) (any, error)) {
	fs := flag.NewFlagSet("mass", flag.ExitOnError)
	f := parseCommon(fs, args)
	p, err := buildPipeline(f)
	if err != nil {
		fatal(err)
	}
	result, err := stage(p)
	if err != nil {
		fatal(err)
	}
	emit(result)
}

// runRollout reports the external-judge win rate of one generation's champion
// against a baseline workspace directory (the reference's rollout/report pair).
func runRollout(ctx context.Context, args []string) {
	fs := flag.NewFlagSet("rollout", flag.ExitOnError)
	var (
		f         = parseCommon(fs, args)
		reference = fs.String("reference", "", "path to a baseline report file")
		trials    = fs.Int("trials", 5, "comparison trials")
	)
	_ = fs.Parse(args)
	p, err := buildPipeline(f)
	if err != nil {
		fatal(err)
	}
	if p.Study.ChampionRun == nil {
		fatal(fmt.Errorf("mass: rollout needs a searched study with a champion run"))
	}
	baseline := mass.Workspace{}
	if *reference != "" {
		raw, err := os.ReadFile(*reference)
		if err != nil {
			fatal(err)
		}
		baseline.Report = string(raw)
	}
	wins := 0
	for i := 0; i < *trials; i++ {
		pref, err := p.Deps.Evaluator.Compare(ctx, p.Study.Task, p.Study.ChampionRun.Workspace, baseline)
		if err != nil {
			fatal(err)
		}
		if pref.Winner == mass.WinnerA {
			wins++
		}
	}
	emit(map[string]any{
		"studyId": f.studyID,
		"trials":  *trials,
		"wins":    wins,
		"winRate": float64(wins) / float64(*trials),
	})
}

func minimalWorkflow() mass.WorkflowSpec {
	return mass.WorkflowSpec{
		ID:      "seed",
		Version: 1,
		Roles: []mass.Role{{
			Name:        "solver",
			Instruction: "Solve the task and produce a report.",
			Contracts: []mass.ContractCheck{
				{Name: "has_report", Kind: mass.ContractBool, Required: true},
			},
		}},
		Hops: []mass.Hop{
			{From: "orchestrator", To: "solver"},
			{From: "solver", To: "orchestrator"},
		},
	}
}

func emit(v any) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(v)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "mass:", err)
	os.Exit(1)
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: mass <plan|search|collect|rank|select|render|export|report|rollout> [flags]

Common flags:
  -study-dir dir   study state directory (default mass-study)
  -study id        study id (default study-1)
  -task "prompt"   task prompt (required to create a study)
  -model name      model for executor/optimizer/evaluator
  -base-url url    OpenAI-compatible endpoint (or OPENAI_BASE_URL)
  -api-key key     API key (or OPENAI_API_KEY)

Stages: plan -> search -> collect -> rank -> select -> render -> export
        report | rollout`)
}
