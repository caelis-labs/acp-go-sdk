package v2

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
)

type sessionOptionsAgent struct{ alpha9Agent }

func (a *sessionOptionsAgent) Initialize(ctx context.Context, req InitializeRequest) (InitializeResponse, error) {
	reply, err := a.alpha9Agent.Initialize(ctx, req)
	reply.Capabilities.Session = &SessionCapabilities{Options: &SessionOptionsCapabilities{}}
	return reply, err
}

func (*sessionOptionsAgent) SessionOptions(_ context.Context, req SessionOptionsRequest) (SessionOptionsResponse, error) {
	return SessionOptionsResponse{Meta: req.Meta}, nil
}

func TestV2SessionOptionsConnection(t *testing.T) {
	for _, impl := range []Agent{&sessionOptionsAgent{}, &alpha9Agent{}} {
		a, b := net.Pipe()
		agent, err := NewAgentSideConnection(impl, a, a)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = agent.Close() })
		client, err := NewClientSideConnection(nil, b, b)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = client.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		t.Cleanup(cancel)

		reply, err := client.Initialize(ctx, testInitializeRequest())
		_, supported := impl.(AgentSessionOptions)
		if err != nil || (reply.Capabilities.Session != nil && reply.Capabilities.Session.Options != nil) != supported {
			t.Fatalf("initialize: %+v, %v", reply, err)
		}
		snapshot, err := client.SessionOptions(ctx, SessionOptionsRequest{
			Cwd: "/tmp", Meta: map[string]json.RawMessage{"fixture": json.RawMessage("true")},
		})
		if !supported {
			var rpcErr *acp.RequestError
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
	const prefix = `{"cwd":"/tmp","mcpServers":[],"configOptions":[{"configId":"model","type":"id","value":"fast"},`
	var req NewSessionRequest
	if err := json.Unmarshal([]byte(prefix+`{"configId":"enabled","type":"boolean","value":false}]}`), &req); err != nil || len(req.ConfigOptions) != 2 || req.ConfigOptions[0].Id == nil || req.ConfigOptions[1].Boolean == nil || req.ConfigOptions[1].Boolean.Value {
		t.Fatalf("initial values: %+v, %v", req, err)
	}
	for _, invalid := range []string{`null`, `{"configId":"model","type":"boolean","value":true}`, `{"configId":"enabled","type":"boolean","value":"true"}`} {
		if err := json.Unmarshal([]byte(prefix+invalid+`]}`), &req); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}

func TestInitialSessionOptionExtension(t *testing.T) {
	for _, wire := range []string{
		`{"configId":"future","type":"_custom","value":null}`,
		`{"configId":"future","type":"_custom","value":{"id":9007199254740993},"_meta":{"x":1}}`} {
		var option InitialSessionConfigOption
		if err := json.Unmarshal([]byte(wire), &option); err != nil || option.Other == nil {
			t.Fatalf("extension: %+v, %v", option, err)
		}
		if b, err := json.Marshal(option); err != nil || string(b) != wire {
			t.Fatalf("extension lost: %s, %v", b, err)
		}
	}
}
