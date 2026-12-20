//go:build unix

package procsup

import (
	"errors"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func groupGone(pgid int) bool { return errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) }

func TestStopKillsWholeTreeAndClearsRecord(t *testing.T) {
	t.Parallel()
	db := openDB(t)
	s := New(db, 200*time.Millisecond)
	// The shell ignores SIGTERM and has a grandchild, so Stop must escalate
	// and reach the whole group.
	p, err := s.Start(t.Context(), "run-1", exec.Command("sh", "-c", `trap "" TERM; sleep 60 & wait`))
	if err != nil {
		t.Fatal(err)
	}
	if count(t, db) != 1 {
		t.Fatal("child not recorded")
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return groupGone(p.PID()) })
	if count(t, db) != 0 {
		t.Fatal("record not cleared")
	}
}

func TestReapKillsSurvivorsOfACrashedBoot(t *testing.T) {
	t.Parallel()
	db := openDB(t)
	first := New(db, time.Second)
	p, err := first.Start(t.Context(), "run-1", exec.Command("sh", "-c", "sleep 60 & wait"))
	if err != nil {
		t.Fatal(err)
	}
	// Simulated crash: the supervisor is abandoned without Stop. A fresh
	// supervisor on the next boot finds the record and reaps the group.
	next := New(db, time.Second)
	n, err := next.Reap(t.Context())
	if err != nil || n != 1 {
		t.Fatalf("reaped %d, %v", n, err)
	}
	eventually(t, func() bool { return groupGone(p.PID()) })
	_ = p.Wait()
	if count(t, db) != 0 {
		t.Fatal("record not cleared after reap")
	}
}

func TestReapSkipsReusedPID(t *testing.T) {
	t.Parallel()
	db := openDB(t)
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); _ = cmd.Wait() }()
	// A record for this PID with a different start time stands for an old
	// child whose PID the OS has since given to an unrelated process.
	if _, err := db.Exec(`INSERT INTO child_processes(pid,start_time,run_id,started_at) VALUES(?,?,?,?)`, cmd.Process.Pid, 1, "old", time.Now()); err != nil {
		t.Fatal(err)
	}
	n, err := New(db, time.Second).Reap(t.Context())
	if err != nil || n != 0 {
		t.Fatalf("reaped %d, %v", n, err)
	}
	if groupGone(cmd.Process.Pid) {
		t.Fatal("unrelated process was killed")
	}
	if count(t, db) != 0 {
		t.Fatal("stale record not cleared")
	}
}

func TestStopAllAndNaturalExit(t *testing.T) {
	t.Parallel()
	db := openDB(t)
	s := New(db, time.Second)
	quick, _ := s.Start(t.Context(), "", exec.Command("true"))
	if err := quick.Wait(); err != nil {
		t.Fatal(err)
	}
	a, _ := s.Start(t.Context(), "", exec.Command("sleep", "60"))
	b, _ := s.Start(t.Context(), "", exec.Command("sleep", "60"))
	s.StopAll()
	if !groupGone(a.PID()) || !groupGone(b.PID()) || count(t, db) != 0 {
		t.Fatal("StopAll left children or records")
	}
}
