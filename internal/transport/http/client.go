package http

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	synctransport "github.com/hugoltsp/go-sync/internal/transport"
)

// ClientConfig configures a Client's connection to one peer's embedded
// HTTPS server.
type ClientConfig struct {
	BaseURL   string // e.g. https://192.168.1.42:8443
	AuthToken string // used when the peer requires a bearer token
	TLSConfig *tls.Config
}

// Client implements transport.Transport over HTTP(S).
type Client struct {
	cfg ClientConfig

	mu        sync.Mutex
	http      *http.Client
	connected bool
}

// New creates a Client for cfg. Call Connect before use.
func New(cfg ClientConfig) *Client {
	return &Client{cfg: cfg}
}

var _ synctransport.Transport = (*Client)(nil)

// Connect implements transport.Transport.
func (c *Client) Connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.http = &http.Client{Transport: &http.Transport{TLSClientConfig: c.cfg.TLSConfig}}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/health", nil)
	if err != nil {
		return fmt.Errorf("%w: building health check request: %v", synctransport.ErrConnection, err)
	}
	c.setAuth(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: connecting to %s: %v", synctransport.ErrConnection, c.cfg.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: health check returned %s", synctransport.ErrConnection, resp.Status)
	}

	c.connected = true
	return nil
}

// Close implements transport.Transport.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.http != nil {
		c.http.CloseIdleConnections()
	}
	c.connected = false
	return nil
}

// IsConnected implements transport.Transport.
func (c *Client) IsConnected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected
}

func (c *Client) markDisconnected() {
	c.mu.Lock()
	c.connected = false
	c.mu.Unlock()
}

func (c *Client) setAuth(req *http.Request) {
	if c.cfg.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.AuthToken)
	}
}

func (c *Client) fileURL(remotePath string) string {
	escaped := (&url.URL{Path: remotePath}).EscapedPath()
	return c.cfg.BaseURL + "/files/" + strings.TrimPrefix(escaped, "/")
}

func (c *Client) httpClient() (*http.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.http == nil || !c.connected {
		return nil, fmt.Errorf("%w: not connected", synctransport.ErrConnection)
	}
	return c.http, nil
}

// SendFile implements transport.Transport.
func (c *Client) SendFile(ctx context.Context, localPath, remotePath string, resumeFromOffset int64) error {
	client, err := c.httpClient()
	if err != nil {
		return err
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

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.fileURL(remotePath), local)
	if err != nil {
		return fmt.Errorf("%w: building request: %v", synctransport.ErrConnection, err)
	}
	c.setAuth(req)
	req.Header.Set("X-Resume-Offset", strconv.FormatInt(resumeFromOffset, 10))

	resp, err := client.Do(req)
	if err != nil {
		c.markDisconnected()
		return fmt.Errorf("%w: sending %s: %v", synctransport.ErrConnection, remotePath, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%w: server rejected upload of %s: %s: %s", synctransport.ErrIO, remotePath, resp.Status, body)
	}
	return nil
}

// ReceiveFile implements transport.Transport.
func (c *Client) ReceiveFile(ctx context.Context, remotePath, localTempPath string, resumeFromOffset int64) error {
	client, err := c.httpClient()
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.fileURL(remotePath), nil)
	if err != nil {
		return fmt.Errorf("%w: building request: %v", synctransport.ErrConnection, err)
	}
	c.setAuth(req)
	if resumeFromOffset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", resumeFromOffset))
	}

	resp, err := client.Do(req)
	if err != nil {
		c.markDisconnected()
		return fmt.Errorf("%w: receiving %s: %v", synctransport.ErrConnection, remotePath, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%w: server rejected download of %s: %s: %s", synctransport.ErrIO, remotePath, resp.Status, body)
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

	if _, err := io.Copy(local, resp.Body); err != nil {
		c.markDisconnected()
		return fmt.Errorf("%w: streaming %s: %v", synctransport.ErrConnection, remotePath, err)
	}
	return nil
}

// RemoteFileSize implements transport.Transport.
func (c *Client) RemoteFileSize(ctx context.Context, remotePath string) (int64, bool, error) {
	client, err := c.httpClient()
	if err != nil {
		return 0, false, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, c.fileURL(remotePath), nil)
	if err != nil {
		return 0, false, fmt.Errorf("%w: building request: %v", synctransport.ErrConnection, err)
	}
	c.setAuth(req)

	resp, err := client.Do(req)
	if err != nil {
		c.markDisconnected()
		return 0, false, fmt.Errorf("%w: %v", synctransport.ErrConnection, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return 0, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return 0, false, fmt.Errorf("%w: unexpected status %s", synctransport.ErrIO, resp.Status)
	}

	size, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("%w: parsing Content-Length: %v", synctransport.ErrIO, err)
	}
	return size, true, nil
}

// RemoteModTime implements transport.Transport.
func (c *Client) RemoteModTime(ctx context.Context, remotePath string) (time.Time, bool, error) {
	client, err := c.httpClient()
	if err != nil {
		return time.Time{}, false, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, c.fileURL(remotePath), nil)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("%w: building request: %v", synctransport.ErrConnection, err)
	}
	c.setAuth(req)

	resp, err := client.Do(req)
	if err != nil {
		c.markDisconnected()
		return time.Time{}, false, fmt.Errorf("%w: %v", synctransport.ErrConnection, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return time.Time{}, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return time.Time{}, false, fmt.Errorf("%w: unexpected status %s", synctransport.ErrIO, resp.Status)
	}

	modTime, err := http.ParseTime(resp.Header.Get("Last-Modified"))
	if err != nil {
		return time.Time{}, false, fmt.Errorf("%w: parsing Last-Modified: %v", synctransport.ErrIO, err)
	}
	return modTime, true, nil
}

// Delete implements transport.Transport.
func (c *Client) Delete(ctx context.Context, remotePath string) error {
	client, err := c.httpClient()
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.fileURL(remotePath), nil)
	if err != nil {
		return fmt.Errorf("%w: building request: %v", synctransport.ErrConnection, err)
	}
	c.setAuth(req)

	resp, err := client.Do(req)
	if err != nil {
		c.markDisconnected()
		return fmt.Errorf("%w: %v", synctransport.ErrConnection, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("%w: unexpected status deleting %s: %s", synctransport.ErrIO, remotePath, resp.Status)
	}
	return nil
}

// Rename implements transport.Transport.
func (c *Client) Rename(ctx context.Context, oldRemotePath, newRemotePath string) error {
	client, err := c.httpClient()
	if err != nil {
		return err
	}

	body, err := json.Marshal(renameRequest{Old: oldRemotePath, New: newRemotePath})
	if err != nil {
		return fmt.Errorf("marshaling rename request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+"/rename", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: building request: %v", synctransport.ErrConnection, err)
	}
	req.Header.Set("Content-Type", "application/json")
	c.setAuth(req)

	resp, err := client.Do(req)
	if err != nil {
		c.markDisconnected()
		return fmt.Errorf("%w: %v", synctransport.ErrConnection, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%w: renaming %s to %s: %s: %s", synctransport.ErrIO, oldRemotePath, newRemotePath, resp.Status, respBody)
	}
	return nil
}
