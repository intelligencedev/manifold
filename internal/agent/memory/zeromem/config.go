// Package zeromem implements Zero-Mem (Xiao et al., arXiv 2607.29377):
// zero-token memory operations for LLM agents. Interaction traces are the
// source of record; retrieval is structured search over an entity-context
// graph and a temporal hierarchy. An optional Jev selector can judge only the
// bounded candidate snapshot after deterministic retrieval.
package zeromem

// Config holds the tunable parameters for the Zero-Mem pipeline. Defaults
// follow the paper where specified (gamma, rho, top-k) and the reference
// implementation elsewhere.
type Config struct {
	// Gamma is the personalized-PageRank damping factor (paper: 0.6).
	Gamma float32
	// Rho is the primary-view fusion weight (paper: 0.6).
	Rho float32
	// TopK is the evidence budget after calibration (paper: top-5).
	TopK int
	// CandidateK is the candidate pool per view before fusion.
	CandidateK int
	// PropagationSteps bounds entity activation propagation (eq 9).
	PropagationSteps int
	// WindowSize is the number of turns per window.
	WindowSize int
	// EpisodeGapSecs starts a new episode when the inter-turn gap exceeds it.
	EpisodeGapSecs int64
	// EpisodeSimThreshold starts a new episode when adjacent window centroid
	// similarity drops below it.
	EpisodeSimThreshold float32
	// LocalSpan is the half-width of a local span around a selected turn.
	LocalSpan int
	// AlignThreshold is the minimum cosine to align a query entity to a graph
	// entity (eq 8).
	AlignThreshold float32
	// PPRIters is the personalized-PageRank power iteration limit.
	PPRIters int
	// EpisodeBeam is how many episodes survive the coarse-to-fine pass.
	EpisodeBeam int
	// WindowBeam is how many windows survive the coarse-to-fine pass.
	WindowBeam int
	// Semantic controls the optional Jev-assisted selection stage. Disabled is
	// the default so existing Zero-Mem behavior remains deterministic.
	Semantic SemanticConfig
}

// SemanticConfig bounds Jev-assisted evidence selection. Mode may be off,
// shadow, or active. Shadow evaluates requests and records diagnostics while
// returning the deterministic result.
type SemanticConfig struct {
	Mode                 string
	CandidateLimit       int
	MaxPairs             int
	MaxQuestions         int
	MaxConcurrent        int
	MaxTextBytes         int
	MinConfidence        float64
	CorrectionConfidence float64
	QuestionVersion      string
	ThresholdProfile     string
}

// DefaultConfig returns the paper/reference defaults.
func DefaultConfig() Config {
	return Config{
		Gamma:               0.6,
		Rho:                 0.6,
		TopK:                5,
		CandidateK:          24,
		PropagationSteps:    2,
		WindowSize:          4,
		EpisodeGapSecs:      6 * 3600,
		EpisodeSimThreshold: 0.35,
		LocalSpan:           2,
		AlignThreshold:      0.55,
		PPRIters:            30,
		EpisodeBeam:         4,
		WindowBeam:          8,
		Semantic: SemanticConfig{
			Mode:                 "off",
			CandidateLimit:       32,
			MaxPairs:             8,
			MaxQuestions:         64,
			MaxConcurrent:        4,
			MaxTextBytes:         2000,
			MinConfidence:        0.55,
			CorrectionConfidence: 0.80,
			QuestionVersion:      "zeromem-v2",
			ThresholdProfile:     "phase1-default",
		},
	}
}
