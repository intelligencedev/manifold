// Package procsup supervises child processes (model servers, MCP servers,
// tool commands) so none outlive the app. On Unix each child leads its own
// process group, which is signalled as a whole; on Windows each child is in a
// Job Object that the OS kills when the app exits, even after a crash. Every
// child is recorded with its start time so the next launch can reap
// survivors of a hard crash without hitting a reused PID.
package procsup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"time"
)

// DefaultGrace is how long Stop waits after a polite signal.
const DefaultGrace = 5 * time.Second

// Record identifies a supervised child across restarts.
type Record struct {
	PID       int    `json:"pid"`
	StartTime int64  `json:"startTime"` // OS-reported start time; guards against PID reuse
	RunID     string `json:"runId,omitempty"`
}

// Migrate creates the child-process registry.
func Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE child_processes (
 pid INTEGER PRIMARY KEY,
 start_time INTEGER NOT NULL,
 run_id TEXT NOT NULL DEFAULT '',
 started_at DATETIME NOT NULL
)`)
	return err
}

// Supervisor starts, stops and reaps children.
type Supervisor struct {
	db    *sql.DB
	grace time.Duration
	mu    sync.Mutex
	live  map[int]*Process
}

// New returns a supervisor; grace <= 0 uses DefaultGrace.
func New(db *sql.DB, grace time.Duration) *Supervisor {
	if grace <= 0 {
		grace = DefaultGrace
	}
	return &Supervisor{db: db, grace: grace, live: map[int]*Process{}}
}

// Process is a running supervised child.
type Process struct {
	cmd      *exec.Cmd
	sup      *Supervisor
	rec      Record
	plat     platform
	waitOnce sync.Once
	waitErr  error
	done     chan struct{}
}

// PID returns the child's process ID.
func (p *Process) PID() int { return p.rec.PID }

// Start launches cmd in its own process group or job and records it.
func (s *Supervisor) Start(ctx context.Context, runID string, cmd *exec.Cmd) (*Process, error) {
	prepare(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &Process{cmd: cmd, sup: s, done: make(chan struct{})}
	plat, err := attach(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("supervise child: %w", err)
	}
	p.plat = plat
	st, err := startTime(cmd.Process.Pid)
	if err != nil {
		p.plat.kill(cmd.Process.Pid)
		_ = cmd.Wait()
		return nil, fmt.Errorf("read child start time: %w", err)
	}
	p.rec = Record{PID: cmd.Process.Pid, StartTime: st, RunID: runID}
	if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO child_processes(pid,start_time,run_id,started_at) VALUES(?,?,?,?)`, p.rec.PID, p.rec.StartTime, runID, time.Now().UTC()); err != nil {
		p.plat.kill(cmd.Process.Pid)
		_ = cmd.Wait()
		return nil, fmt.Errorf("record child: %w", err)
	}
	s.mu.Lock()
	s.live[p.rec.PID] = p
	s.mu.Unlock()
	go p.wait()
	return p, nil
}

func (p *Process) wait() {
	p.waitOnce.Do(func() {
		p.waitErr = p.cmd.Wait()
		p.plat.close()
		_, _ = p.sup.db.Exec(`DELETE FROM child_processes WHERE pid=? AND start_time=?`, p.rec.PID, p.rec.StartTime)
		p.sup.mu.Lock()
		delete(p.sup.live, p.rec.PID)
		p.sup.mu.Unlock()
		close(p.done)
	})
}

// Wait blocks until the child exits.
func (p *Process) Wait() error {
	<-p.done
	return p.waitErr
}

// Stop asks the child's whole tree to exit, waits up to the grace period,
// then kills it.
func (p *Process) Stop() error {
	select {
	case <-p.done:
		return nil
	default:
	}
	p.plat.terminate(p.rec.PID)
	select {
	case <-p.done:
		return nil
	case <-time.After(p.sup.grace):
	}
	p.plat.kill(p.rec.PID)
	<-p.done
	return nil
}

// StopAll stops every live child; Quit calls it after runs checkpoint.
func (s *Supervisor) StopAll() {
	s.mu.Lock()
	procs := make([]*Process, 0, len(s.live))
	for _, p := range s.live {
		procs = append(procs, p)
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, p := range procs {
		wg.Add(1)
		go func() { defer wg.Done(); _ = p.Stop() }()
	}
	wg.Wait()
}

// Reap runs at startup: it kills recorded children that survived a crash of
// an earlier process, skipping any PID now used by a different process.
func (s *Supervisor) Reap(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT pid,start_time,run_id FROM child_processes`)
	if err != nil {
		return 0, err
	}
	var recs []Record
	for rows.Next() {
		var r Record
		if err := rows.Scan(&r.PID, &r.StartTime, &r.RunID); err != nil {
			rows.Close()
			return 0, err
		}
		recs = append(recs, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	killed := 0
	var errs []error
	for _, r := range recs {
		st, err := startTime(r.PID)
		if err == nil && st == r.StartTime {
			if err := reapTree(r.PID); err != nil {
				errs = append(errs, fmt.Errorf("reap pid %d: %w", r.PID, err))
				continue
			}
			killed++
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM child_processes WHERE pid=?`, r.PID); err != nil {
			errs = append(errs, err)
		}
	}
	return killed, errors.Join(errs...)
}
