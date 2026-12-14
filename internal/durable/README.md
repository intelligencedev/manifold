# durable

Background task queue of the desktop app: tasks, attempts (runs), checkpoints, waits and per-task event logs.
`MemoryStore` serves tests and runs without a database. `SQLiteStore` is the store the app uses.
`store_postgres*.go` is retired and is deleted by task P05; nothing below describes it.

## Where the store contract is tested

| File | Holds |
|---|---|
| `store_contract_test.go` | Behavior both stores share. Every test runs against memory and a temporary SQLite file, some after closing and reopening that file. |
| `completion_test.go` | The attempt guard on `CompleteTask` (D01) and the helpers that run one test against every store. |
| `store_difference_test.go` | What each store does today where the two disagree. One test per row of the first table below. |
| `store_gap_test.go` | Defects both stores share. One test per row of the second table below. |

Tests that need a lease to run out run inside a `testing/synctest` bubble and sleep past it. No clock is injected
into the stores.

## Differences between the stores

These are pinned, not endorsed. "Open" means nobody has decided yet which side is right; the recommendation is the
author's.

| Topic | Memory | SQLite | Test | Settled by |
|---|---|---|---|---|
| Claim order within a queue | By task id compared as text (`dtask_10` before `dtask_2`); the time a task became runnable is ignored | By `available_at`, then `created_at` | `TestStoreDifferenceClaimOrder` | Open (D02). Recommend the SQLite order. |
| `EmitEvent` when an answer is already checkpointed | Replaces it | Keeps the first | `TestStoreDifferenceEmitEventOverAnExistingAnswer` | Open (D02). Recommend keeping the first, as `SaveCheckpoint` does. |
| Empty params, headers, payload, checkpoint value | `nil` map, empty value, answer `null` | Empty map, `{}`, answer `{}` | `TestStoreDifferenceEmptyValues` | Open (D02). Only visible to Go callers that compare with `nil`. |
| Wake-up for a task that is still running (`EmitEvent`, `FireDueTimers`, `WakeChildWaits`) | Queues the task at once, so a second worker can claim it next to the live attempt | Leaves it running; `MarkTaskWaiting` queues it when the attempt suspends | `TestStoreDifferenceWakeOfARunningTask` | D02B |
| `FailTask` with a retry left | Does not store failure and error | Stores them on the queued task; a later completion does not clear them | `TestStoreDifferenceFailTask` | Open (D02) |
| `FailTask` for a missing task | `ErrTaskNotFound` | `sql.ErrNoRows` | `TestStoreDifferenceFailTask` | D02C |
| `MarkTaskWaiting` for a missing task or attempt | Invents empty records for both | Changes nothing | `TestStoreDifferenceMarkTaskWaitingOfAnUnknownTask` | D02C |
| Terminal events | None | `task_completed` and `task_cancelled`, appended after the commit; cancelling twice appends twice | `TestStoreDifferenceTerminalEvents` | D02B |
| `FireDueTimers` with limit 0 | No limit | 100 | `TestStoreDifferenceFireDueTimersWithoutLimit` | Open (D02) |
| `ClaimNext` queue argument | Left alone | Normalized in the caller's slice | `TestStoreDifferenceClaimNextAndItsQueueArgument` | Open (D02). Recommend copying. |
| `Heartbeat` for an unknown attempt | `ErrTaskNotFound` | `nil` | `TestStoreDifferenceHeartbeatOfAnUnknownAttempt` | D02C |
| Trimming of event names and task ids | Not trimmed | Trimmed | `TestStoreDifferenceTrimmedArguments` | Open (D02) |
| `ListTasksPage` offset past the end | Reports the clamped offset | Reports the requested offset | `TestStoreDifferenceOffsetBeyondTheLastTask` | Open (D02) |
| `SaveCheckpoint` for a missing task | Stores it | Fails on the foreign key | `TestStoreDifferenceCheckpointOfAnUnknownTask` | D02C |
| Cancelled context | Ignored: the write is applied | The write fails with the context's error | `TestStoreDifferenceWriteWithACancelledContext` | Intended. Memory never blocks. The worker must not rely on either (D02C). |
| Time comparison | `time.Time` | RFC 3339 text of varying length, compared as text: exact to the second only | `TestSQLiteStoreComparesTimesAsText` | Open (D02). Affects claim order, lease expiry, timers and pruning by less than a second. |
| Task and attempt ids | `dtask_1`, `drun_1`, counted per store | Random hex | — | Intended |

## Defects both stores share

| Defect | Test | Closed by |
|---|---|---|
| A final failure writes no terminal event | `TestStoreKnownGapFinalFailureHasNoEvent` | D02B |
| SQLite commits a completion before its event; a failure in between loses the event | `TestSQLiteStoreKnownGapCompletionCommitsBeforeItsEvent` | D02B |
| Completing a child does not wake its parent; the worker does that in a second call | `TestStoreKnownGapCompletionDoesNotWakeTheParent` | D02B |
| A child that fails for good never wakes its parent | `TestWorkerKnownGapFailedChildStrandsItsParent` | D02B |
| A child that finishes between `AwaitChild`'s check and its `CreateWait` is never noticed | `TestStoreKnownGapChildFinishingBeforeTheWaitStrandsItsParent` | D02B |
| After a reclaim the old attempt can still fail or park the task, renew, and write events, checkpoints and waits | `TestStoreKnownGapStaleAttemptWritesAfterReclaim` | D02C |
| A renewal after the lease ran out revives the attempt | `TestStoreKnownGapRenewalRevivesAnExpiredLease` | D02C |
| A failure reported for a cancelled task replaces the cancellation and can requeue the task | `TestStoreKnownGapFailureOverwritesCancellation` | D02C |
| The worker never renews a lease, so long work is handed out twice | `TestWorkerKnownGapLongWorkOutlivesItsLease` | D02C |

## Shared behavior that still needs a decision

Both stores agree here, and the contract tests pin it, but it was never chosen on purpose.

- A reclaim after an expired lease does not count against `RetryPolicy.MaxAttempts`: a task with one allowed attempt
  runs a second time (`TestStoreContractExpiredLeaseIsReclaimed`). Task L02 decides what may be retried after sleep.
- `CancelTaskTree` cancels every task of the tree that is not completed. A failed task becomes cancelled.
- A finished task keeps its idempotency key until it is pruned.

## Read in the code, not pinned by a test

- `SQLiteStore.PruneTerminalTasks` selects the ids and deletes them in separate statements without a transaction. A
  task retried between the two is deleted although it is queued again.
- `SQLiteStore` runs its whole schema (`CREATE ... IF NOT EXISTS`) at the start of every call.
- `durable_outbox` receives a row for every event. Nothing reads it or sets `delivered_at`; rows leave only when
  their task is pruned, and rows of queue events never do.
