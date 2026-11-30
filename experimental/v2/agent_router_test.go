package v2

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
)

type routedStableAgent struct{ acp.Agent }

func (routedStableAgent) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{ProtocolVersion: 1}, nil
}

func (routedStableAgent) NewSession(context.Context, acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	return acp.NewSessionResponse{SessionId: "stable"}, nil
}

type routedExperimentAgent struct{ alpha9Agent }

func (routedExperimentAgent) NewSession(context.Context, NewSessionRequest) (NewSessionResponse, error) {
	return NewSessionResponse{SessionId: "v2"}, nil
}

func testInitializeRequest() InitializeRequest {
	return InitializeRequest{ProtocolVersion: 2, Info: Implementation{Name: "peer", Version: "test"}}
}

func TestNegotiateAgentStdioRoutesTypedSessions(t *testing.T) {
	for _, offered := range []ProtocolVersion{1, 2, 3} {
		t.Run(fmt.Sprint(offered), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			server, stream := net.Pipe()
			defer func() { _ = server.Close() }()
			defer func() { _ = stream.Close() }()
			done := make(chan error, 1)
			go func() {
				peer, err := NegotiateAgentStdio(ctx, routedStableAgent{}, &routedExperimentAgent{}, server, server, acp.ConnectionOptions{})
				if err == nil {
					if peer.V1 != nil {
						defer func() { _ = peer.V1.Close() }()
						err = peer.V1.Wait(ctx)
					} else {
						defer func() { _ = peer.V2.Close() }()
						err = peer.V2.Wait(ctx)
					}
				}
				done <- err
			}()
			client := acp.NewConnection(nil, stream, stream)
			defer func() { _ = client.Close() }()
			if offered == 1 {
				init, err := acp.SendRequest[acp.InitializeResponse](client, ctx, AgentMethodInitialize, acp.InitializeRequest{ProtocolVersion: 1})
				if err != nil || init.ProtocolVersion != 1 {
					t.Fatalf("initialize: %+v %v", init, err)
				}
				s, err := acp.SendRequest[acp.NewSessionResponse](client, ctx, AgentMethodSessionNew, acp.NewSessionRequest{Cwd: "/tmp", McpServers: []acp.McpServer{}})
				if err != nil || s.SessionId != "stable" {
					t.Fatalf("new session: %+v %v", s, err)
				}
			} else {
				view := NewClientSideConnectionView(client, &loopbackClient{})
				req := testInitializeRequest()
				req.ProtocolVersion = offered
				init, err := view.Initialize(ctx, req)
				if err != nil || init.ProtocolVersion != 2 {
					t.Fatalf("initialize: %+v %v", init, err)
				}
				s, err := view.NewSession(ctx, NewSessionRequest{Cwd: "/tmp"})
				if err != nil || s.SessionId != "v2" {
					t.Fatalf("new session: %+v %v", s, err)
				}
			}
			_ = client.Close()
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}
