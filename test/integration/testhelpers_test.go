package integration

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/hugoltsp/go-sync/internal/transport"
)

// splitHostPort parses a "host:port" address (e.g. from a net.Listener)
// into a host string and integer port, as transport configs expect.
func splitHostPort(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("splitting address %q: %v", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("parsing port %q: %v", portStr, err)
	}
	return host, port
}

// acceptHostKey returns an ssh.HostKeyCallback that accepts only want,
// standing in for a known_hosts check against our in-process test server.
func acceptHostKey(want ssh.PublicKey) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if string(key.Marshal()) != string(want.Marshal()) {
			return fmt.Errorf("host key mismatch for %s", hostname)
		}
		return nil
	}
}

// rootedTransport prefixes every remote path with root before delegating
// to inner — our in-process test servers (SSH/SFTP and HTTP) serve real
// files directly at whatever path the client sends, so tests root every
// path under a temp directory rather than the server chrooting itself.
type rootedTransport struct {
	inner transport.Transport
	root  string
}

var _ transport.Transport = (*rootedTransport)(nil)

func (r *rootedTransport) Connect(ctx context.Context) error { return r.inner.Connect(ctx) }
func (r *rootedTransport) Close() error                      { return r.inner.Close() }
func (r *rootedTransport) IsConnected() bool                 { return r.inner.IsConnected() }

func (r *rootedTransport) SendFile(ctx context.Context, localPath, remotePath string, resumeFromOffset int64) error {
	return r.inner.SendFile(ctx, localPath, r.rooted(remotePath), resumeFromOffset)
}

func (r *rootedTransport) ReceiveFile(ctx context.Context, remotePath, localTempPath string, resumeFromOffset int64) error {
	return r.inner.ReceiveFile(ctx, r.rooted(remotePath), localTempPath, resumeFromOffset)
}

func (r *rootedTransport) RemoteFileSize(ctx context.Context, remotePath string) (int64, bool, error) {
	return r.inner.RemoteFileSize(ctx, r.rooted(remotePath))
}

func (r *rootedTransport) RemoteModTime(ctx context.Context, remotePath string) (time.Time, bool, error) {
	return r.inner.RemoteModTime(ctx, r.rooted(remotePath))
}

func (r *rootedTransport) Delete(ctx context.Context, remotePath string) error {
	return r.inner.Delete(ctx, r.rooted(remotePath))
}

func (r *rootedTransport) Rename(ctx context.Context, oldRemotePath, newRemotePath string) error {
	return r.inner.Rename(ctx, r.rooted(oldRemotePath), r.rooted(newRemotePath))
}

func (r *rootedTransport) rooted(p string) string {
	return filepath.Join(r.root, p)
}
