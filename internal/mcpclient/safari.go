package mcpclient

import (
	"context"
	"fmt"
	"time"
)

// Delays are local to Manifold. Never activate or raise the browser.
func prepareSafariCapture(ctx context.Context, args any) error {
	m, ok := args.(map[string]any)
	if !ok {
		return fmt.Errorf("Safari screenshot expects an argument object")
	}
	// Reject old calls from replayed chat history without transferring focus.
	if _, legacy := m["foreground_wait_seconds"]; legacy {
		return fmt.Errorf("foreground activation is disabled; use wait_seconds for a background capture")
	}
	v, ok := m["wait_seconds"]
	if !ok {
		return nil
	}
	delete(m, "wait_seconds")
	var seconds int
	switch n := v.(type) {
	case float64:
		if n >= 1 && n <= 30 && float64(int(n)) == n {
			seconds = int(n)
		}
	case int:
		seconds = n
	}
	if seconds < 1 || seconds > 30 {
		return fmt.Errorf("wait_seconds must be an integer from 1 to 30")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
