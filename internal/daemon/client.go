package daemon

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"runtime"
	"time"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/index"
)

// dialControl connects to a running daemon's control socket
// (contracts/daemon-control.md), returning an error the CLI can treat as
// "no daemon reachable" (falling back to reading the on-disk index
// directly per that contract's guarantee #3).
func dialControl(socketPath string) (net.Conn, error) {
	if runtime.GOOS == "windows" {
		portBytes, err := os.ReadFile(socketPath + ".port")
		if err != nil {
			return nil, fmt.Errorf("no daemon reachable: %w", err)
		}
		return net.DialTimeout("tcp", string(portBytes), 2*time.Second)
	}
	return net.DialTimeout("unix", socketPath, 2*time.Second)
}

func request[T any](socketPath, command string) (T, error) {
	var zero T
	conn, err := dialControl(socketPath)
	if err != nil {
		return zero, err
	}
	defer conn.Close()

	if err := json.NewEncoder(conn).Encode(ControlRequest{Command: command}); err != nil {
		return zero, fmt.Errorf("sending %s request: %w", command, err)
	}

	var resp T
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return zero, fmt.Errorf("decoding %s response: %w", command, err)
	}
	return resp, nil
}

// QueryStatus asks a running daemon for its current status.
func QueryStatus(socketPath string) (StatusResponse, error) {
	return request[StatusResponse](socketPath, "status")
}

// SendStop asks a running daemon to stop, blocking until it has (per the
// control protocol's contract).
func SendStop(socketPath string) (SimpleResponse, error) {
	return request[SimpleResponse](socketPath, "stop")
}

// SendRestart asks a running daemon to restart.
func SendRestart(socketPath string) (SimpleResponse, error) {
	return request[SimpleResponse](socketPath, "restart")
}

// GetStatus reports sync status for cfg's paired directory: it first
// tries the running daemon's control socket, and — per contracts/
// daemon-control.md's guarantee #3 — falls back to reading the on-disk
// index directly if no daemon is reachable, rather than failing outright.
func GetStatus(socketPath string, cfg *config.Config) (StatusResponse, bool, error) {
	resp, err := QueryStatus(socketPath)
	if err == nil {
		resp.DaemonRunning = true
		return resp, true, nil
	}

	idx, loadErr := index.Load(StatePath(cfg))
	if loadErr != nil {
		return StatusResponse{}, false, fmt.Errorf("no daemon reachable and reading on-disk index failed: %w", loadErr)
	}

	view := StatusResponse{OK: true, DaemonRunning: false}
	if last := idx.GetLastSyncTime(); !last.IsZero() {
		view.LastSyncTime = last.UTC().Format(time.RFC3339)
	}
	for _, rec := range idx.Pending() {
		view.PendingFiles = append(view.PendingFiles, rec.Path)
	}
	for _, rec := range idx.Failed() {
		view.FailedFiles = append(view.FailedFiles, FailedFileInfo{Path: rec.Path, ErrorType: rec.LastErrorType})
	}
	return view, false, nil
}

// IsRunning does a cheap liveness pre-check via the PID file, without
// opening a control connection.
func IsRunning(pidPath string) bool {
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return false
	}
	pid := 0
	if _, err := fmt.Sscanf(string(data), "%d", &pid); err != nil || pid <= 0 {
		return false
	}
	return processAlive(pid)
}
