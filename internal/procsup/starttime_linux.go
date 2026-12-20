package procsup

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// startTime reads field 22 (starttime, in clock ticks since boot) of
// /proc/<pid>/stat. The command field may contain spaces, so parse after
// its closing parenthesis.
func startTime(pid int) (int64, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, fmt.Errorf("malformed stat for pid %d", pid)
	}
	fields := strings.Fields(s[i+1:])
	if len(fields) < 20 {
		return 0, fmt.Errorf("short stat for pid %d", pid)
	}
	return strconv.ParseInt(fields[19], 10, 64)
}
