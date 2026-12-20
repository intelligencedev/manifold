//go:build !windows

package terminal

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"manifold/internal/config"
)

func TestToolWaitReturnsProcessExitAndExactOutput(t *testing.T) {
	requireCommand(t, "sh")
	ctx := testContext(t, "build")
	m := NewManager(managerTestConfig(config.ExecConfig{}, "sh"), t.TempDir())
	defer m.Close()
	start, err := NewStartTool(m).Call(ctx, json.RawMessage(`{"command":"sh","args":["-c","read value; printf 'exact E37: bad argument\\n'; exit 37"]}`))
	if err != nil {
		t.Fatal(err)
	}
	s := start.(StartResult)
	if !s.OK || !s.Running {
		t.Fatalf("start: %+v", s)
	}
	readArgs, _ := json.Marshal(ReadRequest{TerminalID: s.TerminalID, WaitForExit: true, SinceSeq: s.NextSeq})
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	waiting, _ := NewReadTool(m).Call(short, readArgs)
	if waiting.(ReadResult).OK || waiting.(ReadResult).ExitCode != nil {
		t.Fatal("cancelled wait reported completion")
	}
	if _, err = m.Write(ctx, WriteRequest{TerminalID: s.TerminalID, Input: "go\n"}); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	value, err := NewReadTool(m).Call(wait, readArgs)
	if err != nil {
		t.Fatal(err)
	}
	result := value.(ReadResult)
	if !result.OK || result.Running || result.ExitCode == nil || *result.ExitCode != 37 || !strings.Contains(result.Output, "exact E37: bad argument") {
		t.Fatalf("%+v", result)
	}
}

func TestForegroundWaitReportsExitAndRuntimeLimit(t *testing.T) {
	requireCommand(t, "sh")
	m := NewManager(managerTestConfig(config.ExecConfig{MaxTerminalRuntimeSeconds: 1}, "sh"), t.TempDir())
	defer m.Close()
	for _, tc := range []struct {
		script   string
		want     int
		timedOut bool
	}{
		{"exit 0", 0, false}, {"exit 19", 19, false}, {"sleep 3", -1, true},
	} {
		result, err := m.Start(testContext(t, "build"), StartRequest{Command: "sh", Args: []string{"-c", tc.script}, WaitForExit: true})
		if err != nil || result.Running || result.ExitCode == nil || *result.ExitCode != tc.want || result.TimedOut != tc.timedOut {
			t.Fatalf("%s: %+v, %v", tc.script, result, err)
		}
	}
}
