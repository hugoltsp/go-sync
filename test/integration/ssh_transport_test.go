package integration

import (
	"context"
	"testing"

	sshtransport "github.com/hugoltsp/go-sync/internal/transport/ssh"
	"github.com/hugoltsp/go-sync/internal/transport/ssh/sshtest"
)

func TestSSHTransport_ContractSuite(t *testing.T) {
	RunTransportContractSuite(t, newSSHFixture)
}

func newSSHFixture(t *testing.T) ContractFixture {
	t.Helper()

	remoteDir := t.TempDir()
	keyDir := t.TempDir()

	keyPath, clientPub, err := sshtest.NewClientKeyFile(keyDir)
	if err != nil {
		t.Fatalf("NewClientKeyFile() error = %v", err)
	}

	server, cleanup, err := sshtest.Start(clientPub)
	if err != nil {
		t.Fatalf("sshtest.Start() error = %v", err)
	}
	t.Cleanup(cleanup)

	host, port := splitHostPort(t, server.Addr)

	client := sshtransport.New(sshtransport.Config{
		Host:            host,
		Port:            port,
		User:            "syncgo-test",
		PrivateKeyPath:  keyPath,
		HostKeyCallback: acceptHostKey(server.HostPublicKey),
	})

	// The SFTP requests in these tests use paths relative to remoteDir,
	// so change the in-process server's working assumption by prefixing:
	// the sftp server package operates on whatever path the client sends,
	// so tests below must send remoteDir-prefixed paths. We wrap Client
	// to do that automatically.
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	return ContractFixture{
		Client:    &rootedTransport{inner: client, root: remoteDir},
		RemoteDir: remoteDir,
	}
}
