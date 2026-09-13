// Package sshtest starts a real, in-process SSH+SFTP server for use by
// transport contract tests (constitution Principle IV: no mocks for the
// Transport contract — a real local server, not a fake).
package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Server is a minimal in-process SSH server exposing an SFTP subsystem.
type Server struct {
	Addr          string
	HostPublicKey ssh.PublicKey

	listener  net.Listener
	clientPub ssh.PublicKey
	sshConfig *ssh.ServerConfig
}

// Start listens on 127.0.0.1:0 and serves SFTP over SSH to any client
// authenticating with clientPublicKey. Call Stop (or the returned
// cleanup) when done.
func Start(clientPublicKey ssh.PublicKey) (*Server, func(), error) {
	hostSigner, hostPub, err := newHostKey()
	if err != nil {
		return nil, nil, fmt.Errorf("generating host key: %w", err)
	}

	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if string(key.Marshal()) != string(clientPublicKey.Marshal()) {
				return nil, fmt.Errorf("unknown public key")
			}
			return nil, nil
		},
	}
	config.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, fmt.Errorf("listening: %w", err)
	}

	srv := &Server{
		Addr:          ln.Addr().String(),
		HostPublicKey: hostPub,
		listener:      ln,
		clientPub:     clientPublicKey,
		sshConfig:     config,
	}

	go srv.serve()

	return srv, func() { _ = srv.Stop() }, nil
}

// Stop closes the listener, refusing further connections. In-flight
// sessions finish naturally when their channel closes.
func (s *Server) Stop() error {
	return s.listener.Close()
}

func (s *Server) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return // listener closed
		}
		go s.handleConn(conn)
	}
}

func (s *Server) handleConn(conn net.Conn) {
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, s.sshConfig)
	if err != nil {
		conn.Close()
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)

	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			newChannel.Reject(ssh.UnknownChannelType, "unsupported channel type")
			continue
		}
		channel, requests, err := newChannel.Accept()
		if err != nil {
			continue
		}
		go handleSession(channel, requests)
	}
}

func handleSession(channel ssh.Channel, requests <-chan *ssh.Request) {
	defer channel.Close()
	for req := range requests {
		if req.Type != "subsystem" || string(req.Payload[4:]) != "sftp" {
			req.Reply(false, nil)
			continue
		}
		req.Reply(true, nil)

		server, err := sftp.NewServer(channel)
		if err != nil {
			return
		}
		_ = server.Serve()
		return
	}
}

func newHostKey() (ssh.Signer, ssh.PublicKey, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, nil, err
	}
	return signer, signer.PublicKey(), nil
}

// NewClientKeyFile generates a fresh ed25519 keypair, writes the private
// key as a PKCS8 PEM file under dir (readable by transport/ssh.Config's
// PrivateKeyPath), and returns that path plus the public key for the
// server's allow-list.
func NewClientKeyFile(dir string) (path string, pub ssh.PublicKey, err error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", nil, err
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return "", nil, err
	}

	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", nil, fmt.Errorf("marshaling private key: %w", err)
	}
	block := &pem.Block{Type: "PRIVATE KEY", Bytes: der}

	keyPath := filepath.Join(dir, "id_ed25519")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600); err != nil {
		return "", nil, fmt.Errorf("writing private key file: %w", err)
	}
	return keyPath, signer.PublicKey(), nil
}
