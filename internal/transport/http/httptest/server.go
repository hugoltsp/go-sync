// Package httptest starts a real, in-process HTTPS server for use by
// transport contract tests (constitution Principle IV: no mocks — a
// real local TLS server, not a fake).
package httptest

import (
	"crypto/tls"
	"net/http"
	nethttptest "net/http/httptest"

	syncgohttp "github.com/hugoltsp/go-sync/internal/transport/http"
)

// Fixture is a running test server plus everything a Client needs to
// talk to it.
type Fixture struct {
	BaseURL   string
	AuthToken string
	Cleanup   func()

	httpServer *nethttptest.Server
}

// Start serves rootDir over HTTPS, protected by a bearer token, using a
// self-signed certificate that the returned Client TLS config trusts.
func Start(rootDir, authToken string) (*Fixture, error) {
	server := syncgohttp.NewServer(syncgohttp.ServerConfig{
		RootDir:   rootDir,
		AuthToken: authToken,
	})

	ts := nethttptest.NewUnstartedServer(server.Handler())
	ts.StartTLS()

	return &Fixture{
		BaseURL:    ts.URL,
		AuthToken:  authToken,
		Cleanup:    ts.Close,
		httpServer: ts,
	}, nil
}

// TLSConfig returns a tls.Config that trusts this fixture's self-signed
// certificate, suitable for Client's ClientConfig.TLSConfig.
func (f *Fixture) TLSConfig() *tls.Config {
	return f.httpServer.Client().Transport.(*http.Transport).TLSClientConfig
}
