package agentd

import (
	"manifold/internal/durable"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSystemSleepBoundaries(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		rec := signalstest.New(t, nil)
		a := &app{singleUser: true, recorder: rec}
		server := Server{app: a}
		start := time.Now().UTC()
		end := a.startChatObservation(chatRunContext(t.Context(), "root"), "root")
		time.Sleep(time.Second)
		server.SetSystemSleeping(true)
		server.SetSystemSleeping(true)
		time.Sleep(time.Minute)
		server.SetSystemSleeping(false)
		time.Sleep(time.Second)
		server.SetSystemSleeping(true)
		time.Sleep(2 * time.Minute)
		server.SetSystemSleeping(false)
		end(signals.ModeStreamed, nil)
		a.observeDurableChat(t.Context(), durable.Task{ID: "task", Queue: durableChatQueue, Name: durableChatRunTaskName, Attempt: 1, CreatedAt: start}, durable.TaskStatusCompleted)
		later := a.startChatObservation(chatRunContext(t.Context(), "other"), "other")
		time.Sleep(time.Second)
		later(signals.ModeStreamed, nil)
		ended := signalstest.Of[signals.RunEnded](rec)
		require.Len(t, ended, 3)
		for _, r := range ended[:2] {
			require.True(t, r.Resumed)
			require.Equal(t, 3*time.Minute, r.Interrupted)
			require.Equal(t, 182*time.Second, r.Wall)
		}
		require.False(t, ended[2].Resumed)
		require.Zero(t, ended[2].Interrupted)
		require.Len(t, signalstest.Of[signals.SleepStarted](rec), 2)
		require.Equal(t, []signals.WakeObserved{{Duration: time.Minute}, {Duration: 2 * time.Minute}}, signalstest.Of[signals.WakeObserved](rec))
		server.draining = true
		server.SetSystemSleeping(true)
		require.Len(t, signalstest.Of[signals.SleepStarted](rec), 2)
	})
}

func TestUnknownSleepDoesNotInventTime(t *testing.T) {
	t.Parallel()
	rec := signalstest.New(t, nil)
	server := Server{app: &app{singleUser: true, recorder: rec}}
	server.SetSystemSleeping(false)
	require.Equal(t, []signals.WakeObserved{{}}, signalstest.Of[signals.WakeObserved](rec))
	event := signals.RunEnded{Wall: time.Hour}
	server.app.power.annotate(time.Now().UTC().Add(-time.Hour), &event)
	require.True(t, event.Resumed)
	require.Zero(t, event.Interrupted)
}

func TestSleepHistoryBoundsAndClockChanges(t *testing.T) {
	t.Parallel()
	var p systemPower
	at := time.Now().UTC().Add(-time.Hour)
	for i := range 65 {
		start := at.Add(time.Duration(i) * time.Second)
		p.observe(start, true)
		require.Nil(t, p.observe(start, true))
		p.observe(start.Add(time.Millisecond), false)
	}
	require.Len(t, p.recent, 64)
	first := signals.RunEnded{}
	p.annotate(at, &first)
	require.True(t, first.Resumed)
	require.Zero(t, first.Interrupted)
	p.observe(at.Add(time.Hour), true)
	require.Equal(t, signals.WakeObserved{}, p.observe(at, false))
}
