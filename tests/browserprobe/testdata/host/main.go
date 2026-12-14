// Command host is built explicitly by the offline native messaging tests.
package main

import (
	"fmt"
	"manifold/tests/browserprobe"
	"os"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	timeout := time.AfterFunc(65*time.Second, func() { os.Exit(1) })
	defer timeout.Stop()
	if err := browserprobe.Serve(os.Args[1], os.Stdin, os.Stdout, time.Now); err != nil {
		fmt.Fprintln(os.Stderr, "browser probe refused")
		os.Exit(1)
	}
}
