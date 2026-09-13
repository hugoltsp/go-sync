// Package ssh implements transport.Transport over SSH/SFTP: key-pair
// authentication (no plaintext passwords) and known_hosts verification to
// guard against MITM, with pkg/sftp providing native seek/resume for
// large-file transfers (research.md).
package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	synctransport "github.com/hugoltsp/go-sync/internal/transport"
)

// Config configures a Transport's connection to one peer.
type Config struct {
	Host           string
	Port           int
	User           string
	PrivateKeyPath string
	KnownHostsPath string

	// RemoteDirectory is the paired directory's absolute path on the
	// peer. The OS's sshd has no notion of "the paired directory" the
	// way our own embedded HTTP server does, so every remotePath this
	// Transport receives (always relative, per contracts/transport.md)
	// is resolved against this root internally — callers must never
	// prepend it themselves.
	RemoteDirectory string

	// HostKeyCallback overrides host-key verification (used by tests,
	// which run an in-process server whose key isn't in any known_hosts
	// file). Production configs should leave this nil and set
	// KnownHostsPath instead.
	HostKeyCallback ssh.HostKeyCallback

	// DialTimeout bounds the initial TCP connect. Defaults to 10s.
	DialTimeout time.Duration
}

// Transport implements transport.Transport over SSH/SFTP.
type Transport struct {
	cfg Config

	mu        sync.Mutex
	client    *ssh.Client
	sftp      *sftp.Client
	connected bool
}

// New creates a Transport for cfg. Call Connect before use.
func New(cfg Config) *Transport {
	return &Transport{cfg: cfg}
}

var _ synctransport.Transport = (*Transport)(nil)

// Connect implements transport.Transport.
func (t *Transport) Connect(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	authMethod, err := publicKeyAuth(t.cfg.PrivateKeyPath)
	if err != nil {
		return fmt.Errorf("loading private key %s: %w", t.cfg.PrivateKeyPath, err)
	}

	hostKeyCallback := t.cfg.HostKeyCallback
	if hostKeyCallback == nil {
		hostKeyCallback, err = knownhosts.New(t.cfg.KnownHostsPath)
		if err != nil {
			return fmt.Errorf("loading known_hosts %s: %w", t.cfg.KnownHostsPath, err)
		}
	}

	clientConfig := &ssh.ClientConfig{
		User:            t.cfg.User,
		Auth:            []ssh.AuthMethod{authMethod},
		HostKeyCallback: hostKeyCallback,
		Timeout:         dialTimeout(t.cfg.DialTimeout),
	}

	addr := net.JoinHostPort(t.cfg.Host, fmt.Sprintf("%d", t.cfg.Port))
	dialer := net.Dialer{Timeout: clientConfig.Timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("%w: dialing %s: %v", synctransport.ErrConnection, addr, err)
	}

	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, clientConfig)
	if err != nil {
		conn.Close()
		return fmt.Errorf("%w: SSH handshake with %s: %v", synctransport.ErrConnection, addr, err)
	}
	client := ssh.NewClient(sshConn, chans, reqs)

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		client.Close()
		return fmt.Errorf("%w: starting SFTP session: %v", synctransport.ErrConnection, err)
	}

	t.client = client
	t.sftp = sftpClient
	t.connected = true
	return nil
}

// Close implements transport.Transport.
func (t *Transport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.connected = false

	var errs []error
	if t.sftp != nil {
		errs = append(errs, t.sftp.Close())
		t.sftp = nil
	}
	if t.client != nil {
		errs = append(errs, t.client.Close())
		t.client = nil
	}
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// IsConnected implements transport.Transport.
func (t *Transport) IsConnected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.connected
}

// resolve joins a caller-supplied relative remote path against this
// Transport's configured RemoteDirectory, so callers (syncengine) never
// need to know or care about the peer's absolute filesystem layout —
// exactly what contracts/transport.md specifies.
func (t *Transport) resolve(remotePath string) string {
	if t.cfg.RemoteDirectory == "" {
		return remotePath
	}
	return path.Join(t.cfg.RemoteDirectory, remotePath)
}

func (t *Transport) markDisconnected() {
	t.mu.Lock()
	t.connected = false
	t.mu.Unlock()
}

// SendFile implements transport.Transport.
func (t *Transport) SendFile(ctx context.Context, localPath, remotePath string, resumeFromOffset int64) error {
	remotePath = t.resolve(remotePath)
	t.mu.Lock()
	sftpClient := t.sftp
	t.mu.Unlock()
	if sftpClient == nil {
		return fmt.Errorf("%w: not connected", synctransport.ErrConnection)
	}

	local, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("%w: opening local file %s: %v", synctransport.ErrIO, localPath, err)
	}
	defer local.Close()

	if resumeFromOffset > 0 {
		if _, err := local.Seek(resumeFromOffset, io.SeekStart); err != nil {
			return fmt.Errorf("%w: seeking local file %s: %v", synctransport.ErrIO, localPath, err)
		}
	}

	flags := os.O_WRONLY | os.O_CREATE
	if resumeFromOffset == 0 {
		flags |= os.O_TRUNC
	}
	remote, err := sftpClient.OpenFile(remotePath, flags)
	if err != nil {
		return t.classifyErr("opening remote file "+remotePath, err)
	}
	defer remote.Close()

	if resumeFromOffset > 0 {
		if _, err := remote.Seek(resumeFromOffset, io.SeekStart); err != nil {
			return fmt.Errorf("%w: seeking remote file %s: %v", synctransport.ErrIO, remotePath, err)
		}
	}

	if _, err := io.Copy(remote, contextReader(ctx, local)); err != nil {
		t.markDisconnected()
		return fmt.Errorf("%w: sending %s: %v", synctransport.ErrConnection, remotePath, err)
	}
	return nil
}

// ReceiveFile implements transport.Transport.
func (t *Transport) ReceiveFile(ctx context.Context, remotePath, localTempPath string, resumeFromOffset int64) error {
	remotePath = t.resolve(remotePath)
	t.mu.Lock()
	sftpClient := t.sftp
	t.mu.Unlock()
	if sftpClient == nil {
		return fmt.Errorf("%w: not connected", synctransport.ErrConnection)
	}

	remote, err := sftpClient.Open(remotePath)
	if err != nil {
		return t.classifyErr("opening remote file "+remotePath, err)
	}
	defer remote.Close()

	if resumeFromOffset > 0 {
		if _, err := remote.Seek(resumeFromOffset, io.SeekStart); err != nil {
			return fmt.Errorf("%w: seeking remote file %s: %v", synctransport.ErrIO, remotePath, err)
		}
	}

	flags := os.O_WRONLY | os.O_CREATE
	if resumeFromOffset == 0 {
		flags |= os.O_TRUNC
	}
	local, err := os.OpenFile(localTempPath, flags, 0o644)
	if err != nil {
		return fmt.Errorf("%w: opening local temp file %s: %v", synctransport.ErrIO, localTempPath, err)
	}
	defer local.Close()

	if resumeFromOffset > 0 {
		if _, err := local.Seek(resumeFromOffset, io.SeekStart); err != nil {
			return fmt.Errorf("%w: seeking local temp file %s: %v", synctransport.ErrIO, localTempPath, err)
		}
	}

	if _, err := io.Copy(local, contextReader(ctx, remote)); err != nil {
		t.markDisconnected()
		return fmt.Errorf("%w: receiving %s: %v", synctransport.ErrConnection, remotePath, err)
	}
	return nil
}

// RemoteFileSize implements transport.Transport.
func (t *Transport) RemoteFileSize(ctx context.Context, remotePath string) (int64, bool, error) {
	remotePath = t.resolve(remotePath)
	t.mu.Lock()
	sftpClient := t.sftp
	t.mu.Unlock()
	if sftpClient == nil {
		return 0, false, fmt.Errorf("%w: not connected", synctransport.ErrConnection)
	}

	info, err := sftpClient.Stat(remotePath)
	if os.IsNotExist(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("%w: statting remote file %s: %v", synctransport.ErrIO, remotePath, err)
	}
	return info.Size(), true, nil
}

// RemoteModTime implements transport.Transport.
func (t *Transport) RemoteModTime(ctx context.Context, remotePath string) (time.Time, bool, error) {
	remotePath = t.resolve(remotePath)
	t.mu.Lock()
	sftpClient := t.sftp
	t.mu.Unlock()
	if sftpClient == nil {
		return time.Time{}, false, fmt.Errorf("%w: not connected", synctransport.ErrConnection)
	}

	info, err := sftpClient.Stat(remotePath)
	if os.IsNotExist(err) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("%w: statting remote file %s: %v", synctransport.ErrIO, remotePath, err)
	}
	return info.ModTime(), true, nil
}

// Delete implements transport.Transport.
func (t *Transport) Delete(ctx context.Context, remotePath string) error {
	remotePath = t.resolve(remotePath)
	t.mu.Lock()
	sftpClient := t.sftp
	t.mu.Unlock()
	if sftpClient == nil {
		return fmt.Errorf("%w: not connected", synctransport.ErrConnection)
	}
	if err := sftpClient.Remove(remotePath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("%w: removing remote file %s: %v", synctransport.ErrIO, remotePath, err)
	}
	return nil
}

// Rename implements transport.Transport.
func (t *Transport) Rename(ctx context.Context, oldRemotePath, newRemotePath string) error {
	oldRemotePath = t.resolve(oldRemotePath)
	newRemotePath = t.resolve(newRemotePath)
	t.mu.Lock()
	sftpClient := t.sftp
	t.mu.Unlock()
	if sftpClient == nil {
		return fmt.Errorf("%w: not connected", synctransport.ErrConnection)
	}

	if err := sftpClient.Rename(oldRemotePath, newRemotePath); err != nil {
		// Best-effort overwrite-rename fallback for servers whose plain
		// Rename refuses to replace an existing destination.
		_ = sftpClient.Remove(newRemotePath)
		if err := sftpClient.Rename(oldRemotePath, newRemotePath); err != nil {
			return fmt.Errorf("%w: renaming %s to %s: %v", synctransport.ErrIO, oldRemotePath, newRemotePath, err)
		}
	}
	return nil
}

// classifyErr distinguishes an SFTP protocol-level failure (permission
// denied, no such file — the session is fine, the operation just
// failed) from a genuine connection problem (constitution Additional
// Constraints: error handling). Only the latter marks the transport
// disconnected, so a permission error on one file doesn't force an
// unnecessary reconnect.
func (t *Transport) classifyErr(context string, err error) error {
	// pkg/sftp normalizes common *sftp.StatusError codes (permission
	// denied, no such file, EOF) into their os/io sentinel equivalents,
	// so those — not just a literal *sftp.StatusError — are what a
	// protocol-level (session-still-fine) failure actually looks like
	// here.
	var statusErr *sftp.StatusError
	if errors.As(err, &statusErr) || errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrNotExist) || errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: %s: %v", synctransport.ErrIO, context, err)
	}
	t.markDisconnected()
	return fmt.Errorf("%w: %s: %v", synctransport.ErrConnection, context, err)
}

func publicKeyAuth(privateKeyPath string) (ssh.AuthMethod, error) {
	keyBytes, err := os.ReadFile(privateKeyPath)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(keyBytes)
	if err != nil {
		return nil, fmt.Errorf("parsing private key: %w", err)
	}
	return ssh.PublicKeys(signer), nil
}

func dialTimeout(d time.Duration) time.Duration {
	if d <= 0 {
		return 10 * time.Second
	}
	return d
}

// contextReader wraps r so a canceled ctx aborts an in-progress io.Copy.
func contextReader(ctx context.Context, r io.Reader) io.Reader {
	return &ctxReader{ctx: ctx, r: r}
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
