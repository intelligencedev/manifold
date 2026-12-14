package retrieve

import (
	"context"
	"slices"
	"time"
)

// AssembleResults runs the post-fusion pipeline: optional graph expansion,
// optional reranking, and final pruning to K.
func AssembleResults(ctx context.Context, g GraphFacade, rr Reranker, plan QueryPlan, opt RetrieveOptions, fused []RetrievedItem) ([]RetrievedItem, map[string]any, error) {
	debug := map[string]any{}

	items := fused
	if opt.GraphAugment && g != nil {
		geOpt := GraphExpandOptions{TopN: min(opt.K, 10), MaxPerSeed: 3, Hops: 1, Boost: 0.01}
		t0 := time.Now()
		var diag GraphDiagnostics
		var err error
		items, diag = ExpandWithGraph(ctx, g, items, geOpt)
		// prefer measured diag, but include wall time as well
		gms := diag.Duration
		if gms <= 0 {
			gms = time.Since(t0)
		}
		debug["graph"] = map[string]any{"expanded": diag.Expanded, "ms": gms.Milliseconds()}
		if err != nil { // currently ExpandWithGraph cannot error, reserved
			return items, debug, err
		}
	}

	outside := func(item RetrievedItem) bool { return !plan.InScope(item.Metadata) }
	items = slices.DeleteFunc(items, outside)
	if opt.Rerank && rr != nil {
		t0 := time.Now()
		out, err := rr.Rerank(ctx, plan.Query, items)
		if err != nil {
			return items, debug, err
		}
		items = slices.DeleteFunc(out, outside)
		debug["rerank_ms"] = time.Since(t0).Milliseconds()
	}

	k := opt.K
	if k <= 0 {
		k = 10
	}
	if len(items) > k {
		items = items[:k]
	}
	return items, debug, nil
}

// GraphFacade is the minimal surface we require from graph within this package.
type GraphFacade interface {
	Neighbors(ctx context.Context, id, rel string) ([]string, error)
}
