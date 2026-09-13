// Package http implements transport.Transport over HTTP(S): TLS is
// mandatory (research.md — no plaintext listener option), with either
// mutual-TLS client certificates or a pre-shared bearer token for
// authentication, and chunked/resumable transfer via an explicit byte
// offset (rather than relying on HTTP Range semantics both ways, so the
// same offset contract holds for both upload and download).
package http

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

// ServerConfig configures the embedded HTTPS server one syncgo daemon
// runs so its peer can push/pull files to/from it.
type ServerConfig struct {
	Addr      string // e.g. ":8443"
	RootDir   string // directory served (the paired directory)
	AuthToken string // if set, requests must carry Authorization: Bearer <token>
	TLSConfig *tls.Config
}

// Server is the embedded HTTPS file server.
type Server struct {
	cfg      ServerConfig
	server   *http.Server
	listener net.Listener
}

// NewServer builds a Server; call Start to begin listening.
func NewServer(cfg ServerConfig) *Server {
	mux := http.NewServeMux()
	s := &Server{cfg: cfg}

	mux.HandleFunc("PUT /files/{path...}", s.auth(s.handlePut))
	mux.HandleFunc("GET /files/{path...}", s.auth(s.handleGet))
	mux.HandleFunc("HEAD /files/{path...}", s.auth(s.handleHead))
	mux.HandleFunc("DELETE /files/{path...}", s.auth(s.handleDelete))
	mux.HandleFunc("POST /rename", s.auth(s.handleRename))
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })

	s.server = &http.Server{
		Addr:      cfg.Addr,
		Handler:   mux,
		TLSConfig: cfg.TLSConfig,
	}
	return s
}

// Start begins serving on a listener bound to cfg.Addr (or an
// already-open one, for tests) and returns immediately; call Stop or
// cancel to shut down.
func (s *Server) Start(ln net.Listener) error {
	s.listener = ln
	go func() {
		_ = s.server.ServeTLS(ln, "", "") // certs are already in TLSConfig
	}()
	return nil
}

// Handler returns the server's http.Handler, so tests can drive it
// through httptest.Server instead of Start's real-listener path.
func (s *Server) Handler() http.Handler {
	return s.server.Handler
}

// Addr returns the address the server is actually listening on.
func (s *Server) Addr() string {
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return s.cfg.Addr
}

// Stop shuts the server down.
func (s *Server) Stop() error {
	return s.server.Close()
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.AuthToken != "" {
			got := r.Header.Get("Authorization")
			if got != "Bearer "+s.cfg.AuthToken {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		next(w, r)
	}
}

func (s *Server) resolve(relPath string) (string, error) {
	clean := filepath.Clean("/" + relPath)
	return filepath.Join(s.cfg.RootDir, clean), nil
}

func (s *Server) handlePut(w http.ResponseWriter, r *http.Request) {
	path, err := s.resolve(r.PathValue("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	offset := int64(0)
	if v := r.Header.Get("X-Resume-Offset"); v != "" {
		offset, err = strconv.ParseInt(v, 10, 64)
		if err != nil {
			http.Error(w, "invalid X-Resume-Offset", http.StatusBadRequest)
			return
		}
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	flags := os.O_WRONLY | os.O_CREATE
	if offset == 0 {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()

	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	if _, err := io.Copy(f, r.Body); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	path, err := s.resolve(r.PathValue("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}

func (s *Server) handleHead(w http.ResponseWriter, r *http.Request) {
	path, err := s.resolve(r.PathValue("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("Last-Modified", info.ModTime().UTC().Format(http.TimeFormat))
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	path, err := s.resolve(r.PathValue("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type renameRequest struct {
	Old string `json:"old"`
	New string `json:"new"`
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	var req renameRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("decoding request: %v", err), http.StatusBadRequest)
		return
	}
	oldPath, err := s.resolve(req.Old)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	newPath, err := s.resolve(req.New)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
