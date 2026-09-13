package daemon

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

// ControlRequest is the JSON request shape over the control socket
// (contracts/daemon-control.md).
type ControlRequest struct {
	Command string `json:"command"`
}

// FailedFileInfo is one entry in a StatusResponse's FailedFiles.
type FailedFileInfo struct {
	Path      string `json:"path"`
	ErrorType string `json:"error_type"`
}

// StatusResponse is the JSON response to a "status" command over the
// control socket. DaemonRunning is not part of that wire protocol (a
// response received at all implies the daemon is running) — it's set
// afterward by the CLI layer (`syncgo status`/`syncgo daemon status`,
// contracts/cli.md) once it knows whether a daemon was actually reached.
type StatusResponse struct {
	OK            bool             `json:"ok"`
	DaemonRunning bool             `json:"daemon_running"`
	LastSyncTime  string           `json:"last_sync_time,omitempty"`
	PendingFiles  []string         `json:"pending_files,omitempty"`
	FailedFiles   []FailedFileInfo `json:"failed_files,omitempty"`
	Error         string           `json:"error,omitempty"`
}

// SimpleResponse is the JSON response to "stop"/"restart".
type SimpleResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// controlSignal hands a stop/restart request from the control server to
// whatever owns the run loop (internal/cli's daemon-start command),
// which acknowledges completion by closing Ack once the daemon has
// actually stopped (constitution: stop/restart must not report success
// until shutdown genuinely finished).
type controlSignal struct {
	Ack chan struct{}
}

// ControlServer exposes status/stop/restart over a local control socket:
// a Unix domain socket on Linux/macOS, or a loopback TCP port (recorded
// in a port file next to socketPath) on Windows (research.md).
type ControlServer struct {
	daemon     *Daemon
	socketPath string
	pidPath    string

	listener net.Listener

	stopCh    chan controlSignal
	restartCh chan controlSignal
}

// NewControlServer creates a ControlServer for d. socketPath is where the
// Unix socket (or, on Windows, the port-file) lives; pidPath is the PID
// file used for a cheap liveness pre-check.
func NewControlServer(d *Daemon, socketPath, pidPath string) *ControlServer {
	return &ControlServer{
		daemon:     d,
		socketPath: socketPath,
		pidPath:    pidPath,
		stopCh:     make(chan controlSignal),
		restartCh:  make(chan controlSignal),
	}
}

// StopRequests delivers a controlSignal for every "stop" command
// received; the receiver must close sig.Ack once the daemon has fully
// stopped.
func (s *ControlServer) StopRequests() <-chan controlSignal { return s.stopCh }

// RestartRequests delivers a controlSignal for every "restart" command
// received; the receiver must close sig.Ack once the daemon has stopped
// and is about to start again.
func (s *ControlServer) RestartRequests() <-chan controlSignal { return s.restartCh }

// Start begins listening for control connections and writes the PID
// file.
func (s *ControlServer) Start() error {
	if err := os.MkdirAll(filepath.Dir(s.socketPath), 0o755); err != nil {
		return fmt.Errorf("creating control directory: %w", err)
	}

	var ln net.Listener
	var err error

	if runtime.GOOS == "windows" {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			portFile := s.socketPath + ".port"
			if werr := os.WriteFile(portFile, []byte(ln.Addr().String()), 0o600); werr != nil {
				return fmt.Errorf("writing control port file: %w", werr)
			}
		}
	} else {
		_ = os.Remove(s.socketPath)
		ln, err = net.Listen("unix", s.socketPath)
	}
	if err != nil {
		return fmt.Errorf("starting control listener: %w", err)
	}
	s.listener = ln

	if err := os.WriteFile(s.pidPath, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return fmt.Errorf("writing pid file: %w", err)
	}

	go s.serve()
	return nil
}

// Stop closes the listener and removes the socket/PID files.
func (s *ControlServer) Stop() error {
	err := s.listener.Close()
	_ = os.Remove(s.pidPath)
	if runtime.GOOS == "windows" {
		_ = os.Remove(s.socketPath + ".port")
	} else {
		_ = os.Remove(s.socketPath)
	}
	return err
}

func (s *ControlServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *ControlServer) handle(conn net.Conn) {
	defer conn.Close()

	var req ControlRequest
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		return
	}

	enc := json.NewEncoder(conn)
	switch req.Command {
	case "status":
		enc.Encode(s.statusResponse())
	case "stop":
		ack := make(chan struct{})
		s.stopCh <- controlSignal{Ack: ack}
		<-ack
		enc.Encode(SimpleResponse{OK: true})
	case "restart":
		ack := make(chan struct{})
		s.restartCh <- controlSignal{Ack: ack}
		<-ack
		enc.Encode(SimpleResponse{OK: true})
	default:
		enc.Encode(SimpleResponse{OK: false, Error: fmt.Sprintf("unknown command %q", req.Command)})
	}
}

func (s *ControlServer) statusResponse() StatusResponse {
	resp := StatusResponse{OK: true}

	last := s.daemon.LastSyncTime()
	if !last.IsZero() {
		resp.LastSyncTime = last.UTC().Format(time.RFC3339)
	}
	for _, rec := range s.daemon.Index.Pending() {
		resp.PendingFiles = append(resp.PendingFiles, rec.Path)
	}
	for _, rec := range s.daemon.Index.Failed() {
		resp.FailedFiles = append(resp.FailedFiles, FailedFileInfo{Path: rec.Path, ErrorType: rec.LastErrorType})
	}
	return resp
}
