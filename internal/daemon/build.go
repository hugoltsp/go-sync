package daemon

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"

	"github.com/hugoltsp/go-sync/internal/config"
	"github.com/hugoltsp/go-sync/internal/transport"
	httptransport "github.com/hugoltsp/go-sync/internal/transport/http"
	sshtransport "github.com/hugoltsp/go-sync/internal/transport/ssh"
)

// buildTransport constructs the Transport implementation cfg selects,
// configured from cfg.Remote — the sync engine and daemon loop never see
// SSH- or HTTP-specific types past this point (constitution: Transport
// abstraction).
func buildTransport(cfg *config.Config) (transport.Transport, error) {
	switch cfg.Transport {
	case config.TransportSSH:
		return sshtransport.New(sshtransport.Config{
			Host:            cfg.Remote.Host,
			Port:            portOrDefault(cfg.Remote.Port, 22),
			User:            cfg.Remote.User,
			PrivateKeyPath:  cfg.Remote.IdentityFile,
			KnownHostsPath:  cfg.Remote.KnownHosts,
			RemoteDirectory: cfg.Remote.RemoteDirectory,
		}), nil

	case config.TransportHTTP:
		tlsConfig, err := buildTLSConfig(cfg)
		if err != nil {
			return nil, err
		}
		baseURL := fmt.Sprintf("https://%s:%d", cfg.Remote.Host, portOrDefault(cfg.Remote.Port, 8443))
		return httptransport.New(httptransport.ClientConfig{
			BaseURL:   baseURL,
			AuthToken: cfg.Remote.AuthToken,
			TLSConfig: tlsConfig,
		}), nil

	default:
		return nil, fmt.Errorf("unsupported transport %q", cfg.Transport)
	}
}

func buildTLSConfig(cfg *config.Config) (*tls.Config, error) {
	tlsConfig := &tls.Config{}
	if cfg.Remote.TLS == nil {
		// No pinned CA: encrypted but unauthenticated at the TLS layer;
		// the bearer token is what authenticates the peer instead. See
		// adr/0013-http-transport-security-resume-and-embedded-server.md.
		tlsConfig.InsecureSkipVerify = true
		return tlsConfig, nil
	}

	if cfg.Remote.TLS.CACert != "" {
		caPEM, err := os.ReadFile(cfg.Remote.TLS.CACert)
		if err != nil {
			return nil, fmt.Errorf("reading CA cert %s: %w", cfg.Remote.TLS.CACert, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, fmt.Errorf("no certificates found in %s", cfg.Remote.TLS.CACert)
		}
		tlsConfig.RootCAs = pool
	}

	if cfg.Remote.TLS.ClientCert != "" && cfg.Remote.TLS.ClientKey != "" {
		cert, err := tls.LoadX509KeyPair(cfg.Remote.TLS.ClientCert, cfg.Remote.TLS.ClientKey)
		if err != nil {
			return nil, fmt.Errorf("loading client certificate: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	return tlsConfig, nil
}

func portOrDefault(port, def int) int {
	if port == 0 {
		return def
	}
	return port
}
