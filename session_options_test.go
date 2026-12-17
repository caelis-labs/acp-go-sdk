package acp

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
)

type sessionOptionsAgent struct{ minimalAgent }

func (sessionOptionsAgent) Initialize(context.Context, InitializeRequest) (InitializeResponse, error) {
	return InitializeResponse{ProtocolVersion: 1, AgentCapabilities: AgentCapabilities{
		SessionCapabilities: SessionCapabilities{Options: &SessionOptionsCapabilities{}},
	}}, nil
}

func (sessionOptionsAgent) SessionOptions(_ context.Context, req SessionOptionsRequest) (SessionOptionsResponse, error) {
	return SessionOptionsResponse{Meta: req.Meta}, nil
}

func TestStableSessionOptionsConnection(t *testing.T) {
	for _, impl := range []Agent{sessionOptionsAgent{}, minimalAgent{}} {
		a, b := net.Pipe()
		agent := NewAgentSideConnection(impl, a, a)
		client := NewClientSideConnection(nil, b, b)
		t.Cleanup(func() { _ = agent.Close() })
		t.Cleanup(func() { _ = client.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		t.Cleanup(cancel)

		reply, err := client.Initialize(ctx, InitializeRequest{ProtocolVersion: 1})
		_, supported := impl.(AgentSessionOptions)
		if err != nil || (reply.AgentCapabilities.SessionCapabilities.Options != nil) != supported {
			t.Fatalf("initialize: %+v, %v", reply, err)
		}
		snapshot, err := client.SessionOptions(ctx, SessionOptionsRequest{
			Cwd: "/tmp", Meta: map[string]json.RawMessage{"fixture": json.RawMessage("true")},
		})
		if !supported {
			var rpcErr *RequestError
			if !errors.As(err, &rpcErr) || rpcErr.Code != -32601 {
				t.Fatalf("unsupported query: %v", err)
			}
			continue
		}
		if err != nil || string(snapshot.Meta["fixture"]) != "true" {
			t.Fatalf("query options: %+v, %v", snapshot, err)
		}
	}
}

func TestInitialSessionOptions(t *testing.T) {
	const prefix = `{"cwd":"/tmp","mcpServers":[],"configOptions":[{"configId":"model","value":"fast"},`
	var req NewSessionRequest
	if err := json.Unmarshal([]byte(prefix+`{"configId":"enabled","type":"boolean","value":false}]}`), &req); err != nil || len(req.ConfigOptions) != 2 || req.ConfigOptions[0].ValueId == nil || req.ConfigOptions[1].Boolean == nil || req.ConfigOptions[1].Boolean.Value {
		t.Fatalf("initial values: %+v, %v", req, err)
	}
	for _, invalid := range []string{`null`, `{"configId":"model","type":"boolean","value":true}`, `{"configId":"enabled","type":"boolean","value":"true"}`} {
		if err := json.Unmarshal([]byte(prefix+invalid+`]}`), &req); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}

func TestSessionOptionsCapabilityRecovery(t *testing.T) {
	for _, group := range []string{`{"title":{}}`, `{"title":{},"options":null}`, `{"title":{},"options":false}`} {
		var caps AgentCapabilities
		if err := json.Unmarshal([]byte(`{"sessionCapabilities":`+group+`}`), &caps); err != nil || caps.SessionCapabilities.Options != nil || caps.SessionCapabilities.Title == nil {
			t.Fatalf("%s: %+v, %v", group, caps, err)
		}
	}
}
