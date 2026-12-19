package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/durable"
	"manifold/internal/llm"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
	"net"
	"os"
	"runtime"
	"strings"
	"syscall"
)

func TestSystemSleepPausesTheDurableWorker(t *testing.T) {
	t.Parallel()
	store := durable.NewMemoryStore()
	worker := durable.NewWorker(store, durable.NewClient(store), durable.NewRegistry(), durable.WorkerOptions{})
	server := Server{app: &app{singleUser: true, recorder: signalstest.New(t, nil), durableWorker: worker}}
	server.SetSystemSleeping(true)
	assert.True(t, worker.Paused(), "a run must not start or continue while the computer sleeps")
	// A dark wake sends no notification; a repeated sleep notice keeps the pause.
	server.SetSystemSleeping(true)
	assert.True(t, worker.Paused())
	server.SetSystemSleeping(false)
	assert.False(t, worker.Paused())
}

func TestDurableInterruptIsRecordedAndShown(t *testing.T) {
	t.Parallel()
	for reason, want := range map[string]struct {
		signal signals.InterruptReason
		phase  string
	}{
		durable.RunErrorPaused:        {signals.InterruptSystemSleep, chatRunPhasePausedSleep},
		durable.RunErrorLeaseExpired:  {signals.InterruptLeaseExpired, chatRunPhaseReclaimed},
		durable.RunErrorWorkerStopped: {signals.InterruptWorkerStopped, chatRunPhaseReclaimed},
	} {
		rec := signalstest.New(t, nil)
		store := durable.NewMemoryStore()
		a := &app{recorder: rec, durableStore: store}
		task, _, err := store.SpawnTask(t.Context(), durable.SpawnRequest{Queue: durableChatQueue, Name: durableChatRunTaskName, UserID: systemUserID})
		require.NoError(t, err)

		a.observeDurableInterrupt(t.Context(), task, reason)

		require.Equal(t, []signals.RunInterrupted{{Reason: want.signal}}, signalstest.Of[signals.RunInterrupted](rec), reason)
		events, _, _, err := store.ListTaskEvents(t.Context(), systemUserID, task.ID, 0)
		require.NoError(t, err)
		require.Len(t, events, 1)
		payload := durableChatStreamPayload(task.ID, events[0])
		assert.Equal(t, chatRunStatusEvent, payload["type"])
		assert.Equal(t, want.phase, payload["phase"])
		assert.Equal(t, string(want.signal), payload["reason"])

		// Work that is not a desktop chat run is left alone.
		a.observeDurableInterrupt(t.Context(), durable.Task{ID: "other", Queue: "pulse", Name: "tick"}, reason)
		assert.Len(t, signalstest.Of[signals.RunInterrupted](rec), 1)
	}
}

func TestChatRunErrorPayloadNamesTheRecovery(t *testing.T) {
	t.Parallel()
	limit := &llm.OutputLimitError{Kind: llm.OutputLimitReasoning, ResponseID: "gen-1"}
	exhausted := &agent.RecoveryExhaustedError{Step: 14, Reason: agent.ExhaustedOutputLimit, Kind: llm.OutputLimitReasoning, Tries: 3, ProviderLimit: true, Cause: limit}

	payload := chatRunErrorPayload(fmt.Errorf("step: %w", exhausted))
	assert.Equal(t, "recovery_exhausted", payload["code"])
	assert.Equal(t, agent.ExhaustedOutputLimit, payload["reason"])
	assert.Equal(t, "reasoning", payload["kind"])
	assert.Equal(t, true, payload["recoverable"])
	assert.Contains(t, payload["data"], "Completed work is saved")
	assert.True(t, isOutputLimitFailure(exhausted.Error()))

	payload = chatRunErrorPayload(limit)
	assert.Equal(t, "output_limit", payload["code"])
	assert.True(t, isOutputLimitFailure(limit.Error()))

	payload = chatRunErrorPayload(errors.New("boom"))
	assert.NotContains(t, payload, "code")
	assert.False(t, isOutputLimitFailure("boom"))
}

// A status between deltas must not be read as the end of a model step, or a
// resumed run would keep half a reply it is about to write again.
func TestRunStatusKeepsUnfinishedTextOpen(t *testing.T) {
	t.Parallel()
	var text unfinishedChatText
	text.observe(map[string]any{"type": "delta", "data": "half"})
	text.observe(buildChatRunStatusPayload(agent.InferenceStatus{Step: 2, Phase: string(llm.PhaseRecoveringOutput), Try: 2, MaxTries: 3, Strategy: "reduce_reasoning", Kind: "reasoning"}))
	assert.Equal(t, 4, text.units)

	first := buildChatRunStatusPayload(agent.InferenceStatus{Phase: "waiting_provider", Try: 1})
	time.Sleep(time.Millisecond)
	second := buildChatRunStatusPayload(agent.InferenceStatus{Phase: "waiting_provider", Try: 1})
	assert.NotEqual(t, durableChatEventFingerprint(first), durableChatEventFingerprint(second), "a repeated phase after a restart must still be written")
	assert.NotContains(t, first, "strategy")
}

func TestResumeGrantsARecoveryEpoch(t *testing.T) {
	t.Parallel()
	store := durable.NewMemoryStore()
	a := &app{durableStore: store, durableClient: durable.NewClient(store)}
	task, _, err := store.SpawnTask(t.Context(), durable.SpawnRequest{Queue: durableChatQueue, Name: durableChatRunTaskName, UserID: systemUserID, RetryPolicy: durable.RetryPolicy{MaxAttempts: 1}})
	require.NoError(t, err)
	epoch := func() int {
		raw, found, err := store.GetCheckpoint(t.Context(), task.ID, "recovery:epoch")
		require.NoError(t, err)
		if !found {
			return 0
		}
		var value struct{ N int }
		require.NoError(t, json.Unmarshal(raw, &value))
		return value.N
	}
	fail := func() {
		claimed, run, ok, err := store.ClaimNext(t.Context(), []string{durableChatQueue}, "w", time.Minute)
		require.NoError(t, err)
		require.True(t, ok)
		require.NoError(t, store.FailTask(context.WithoutCancel(t.Context()), claimed.ID, run.ID, nil, "recovery exhausted", time.Time{}))
	}

	// Attaching to a run that is not failed grants nothing.
	_, retried, err := a.resumeOrAttachDurableChatRun(t.Context(), systemUserID, task.ID)
	require.NoError(t, err)
	assert.False(t, retried)
	assert.Zero(t, epoch())

	for want := 1; want <= 2; want++ {
		fail()
		resumed, retried, err := a.resumeOrAttachDurableChatRun(t.Context(), systemUserID, task.ID)
		require.NoError(t, err)
		assert.True(t, retried)
		assert.Equal(t, durable.TaskStatusQueued, resumed.Status)
		assert.Equal(t, want, epoch())
	}
}

func TestChatRunErrorPayloadExplainsLocalNetworkBlock(t *testing.T) {
	t.Parallel()
	err := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("192.168.1.7"), Port: 80}, Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}
	data, _ := chatRunErrorPayload(err)["data"].(string)
	assert.Equal(t, runtime.GOOS == "darwin", strings.Contains(data, llm.LocalNetworkAdvice))
}
