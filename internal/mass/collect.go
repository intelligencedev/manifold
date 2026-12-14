package mass

import (
	"context"
	"fmt"
	"sync"
)

// CollectSeed derives the seed for the i-th collected rollout. Collected seeds
// live in their own band so they never collide with search iteration seeds.
func CollectSeed(cfg CollectConfig, i int) int64 {
	return cfg.SeedBase + 1_000_000 + int64(i)
}

// Collect runs the champion workflow SeedsPerTask times with distinct seeds and
// gathers the trajectories the outer loop will rank and select.
func Collect(ctx context.Context, study *Study, executor Executor) ([]RunRecord, error) {
	if executor == nil {
		return nil, fmt.Errorf("mass: collect needs an executor")
	}
	if study.Champion == nil {
		return nil, fmt.Errorf("mass: collect needs a champion workflow")
	}
	n := study.Collect.SeedsPerTask
	if n <= 0 {
		n = 18
	}
	concurrency := study.Collect.MaxConcurrency
	if concurrency <= 0 {
		concurrency = 4
	}

	var (
		mu       sync.Mutex
		records  []RunRecord
		firstErr error
		wg       sync.WaitGroup
	)
	sem := make(chan struct{}, concurrency)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			seed := CollectSeed(study.Collect, i)

			mu.Lock()
			budgetErr := checkBudget(study.Budget)
			mu.Unlock()
			if budgetErr != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = budgetErr
				}
				mu.Unlock()
				return
			}

			run, err := executor.Execute(ctx, ExecuteRequest{
				Task: study.Task,
				Spec: *study.Champion,
				Seed: seed,
			})

			mu.Lock()
			defer mu.Unlock()
			study.Budget.SpentTokens += run.Tokens
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			records = append(records, newRunRecord(study, *study.Champion, run, seed))
		}(i)
	}
	wg.Wait()
	if firstErr != nil {
		return records, firstErr
	}
	return records, ctx.Err()
}
