package integration

import (
	"context"
	"testing"

	httptransport "github.com/hugoltsp/go-sync/internal/transport/http"
	httptesthelper "github.com/hugoltsp/go-sync/internal/transport/http/httptest"
)

func TestHTTPTransport_ContractSuite(t *testing.T) {
	RunTransportContractSuite(t, newHTTPFixture)
}

func newHTTPFixture(t *testing.T) ContractFixture {
	t.Helper()

	remoteDir := t.TempDir()
	fixture, err := httptesthelper.Start(remoteDir, "test-token")
	if err != nil {
		t.Fatalf("httptesthelper.Start() error = %v", err)
	}
	t.Cleanup(fixture.Cleanup)

	client := httptransport.New(httptransport.ClientConfig{
		BaseURL:   fixture.BaseURL,
		AuthToken: fixture.AuthToken,
		TLSConfig: fixture.TLSConfig(),
	})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	return ContractFixture{
		Client:    client,
		RemoteDir: remoteDir,
	}
}
