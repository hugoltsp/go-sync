//go:build windows

package daemon

import "os"

// processAlive reports whether pid refers to a live process. On Windows,
// os.FindProcess succeeding is treated as "alive" — a known
// simplification (Windows doesn't have a POSIX signal-0 equivalent in
// the standard library); IsRunning is only a cheap pre-check anyway, and
// the control-socket connection attempt that follows is authoritative.
func processAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	return err == nil && proc != nil
}
