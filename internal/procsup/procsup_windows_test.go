//go:build windows

package procsup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const helperEnv = "MANIFOLD_PROCSUP_HELPER"

// gone reports whether pid has exited (or never existed).
func gone(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	ev, err := windows.WaitForSingleObject(h, 0)
	return err == nil && ev == windows.WAIT_OBJECT_0
}

// TestProcHelper is the child the tests start: in "parent" mode it starts a
// grandchild (inheriting the Job Object), records its PID, and waits.
func TestProcHelper(t *testing.T) {
	mode := os.Getenv(helperEnv)
	switch mode {
	case "":
		t.Skip("helper process only")
	case "parent":
		gc := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
		gc.Env = append(os.Environ(), helperEnv+"=sleep")
		if err := gc.Start(); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(os.Getenv(helperEnv+"_PIDFILE"), []byte(strconv.Itoa(gc.Process.Pid)), 0o600)
	}
	time.Sleep(5 * time.Minute)
}

func helperTree(t *testing.T) (*exec.Cmd, string) {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
	cmd.Env = append(os.Environ(), helperEnv+"=parent", helperEnv+"_PIDFILE="+pidFile)
	return cmd, pidFile
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	var pid int
	eventually(t, func() bool {
		b, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil && pid > 0
	})
	return pid
}

func TestStopTerminatesTheWholeJobAndClearsRecord(t *testing.T) {
	t.Parallel()
	db := openDB(t)
	s := New(db, 200*time.Millisecond)
	cmd, pidFile := helperTree(t)
	p, err := s.Start(t.Context(), "run-1", cmd)
	if err != nil {
		t.Fatal(err)
	}
	grandchild := readPID(t, pidFile)
	if count(t, db) != 1 || gone(grandchild) {
		t.Fatal("child not recorded or grandchild not running")
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return gone(p.PID()) && gone(grandchild) })
	if count(t, db) != 0 {
		t.Fatal("record not cleared")
	}
}

func TestReapClearsRecordsOfACrashedBoot(t *testing.T) {
	t.Parallel()
	db := openDB(t)
	first := New(db, time.Second)
	cmd, _ := helperTree(t)
	p, err := first.Start(t.Context(), "run-1", cmd)
	if err != nil {
		t.Fatal(err)
	}
	// Abandoned without Stop, as after a crash. Reap must end the survivor
	// (in a real crash the Job Object has already done so) and clear it.
	if _, err := New(db, time.Second).Reap(t.Context()); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return gone(p.PID()) })
	_ = p.Wait()
	if count(t, db) != 0 {
		t.Fatal("record not cleared after reap")
	}
}

func TestStopAllAndNaturalExitOnWindows(t *testing.T) {
	t.Parallel()
	db := openDB(t)
	s := New(db, time.Second)
	quick, err := s.Start(t.Context(), "", exec.Command("cmd", "/c", "exit 0"))
	if err != nil {
		t.Fatal(err)
	}
	if err := quick.Wait(); err != nil {
		t.Fatal(err)
	}
	sleeper := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
	sleeper.Env = append(os.Environ(), helperEnv+"=sleep")
	a, _ := s.Start(t.Context(), "", sleeper)
	b, _ := s.Start(t.Context(), "", exec.Command("ping", "-n", "300", "127.0.0.1"))
	s.StopAll()
	eventually(t, func() bool { return gone(a.PID()) && gone(b.PID()) })
	if count(t, db) != 0 {
		t.Fatal("StopAll left records")
	}
}
