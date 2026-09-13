//go:build !windows

package daemon

import "syscall"

// processAlive reports whether pid refers to a live process, using the
// POSIX convention that signal 0 checks existence/permission without
// actually sending anything.
func processAlive(pid int) bool {
	return syscall.Kill(pid, syscall.Signal(0)) == nil
}
