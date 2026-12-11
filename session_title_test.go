package acp

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
)

type sessionTitleAgent struct{ minimalAgent }

func (sessionTitleAgent) Initialize(context.Context, InitializeRequest) (InitializeResponse, error) {
	return InitializeResponse{ProtocolVersion: 1, AgentCapabilities: AgentCapabilities{
		SessionCapabilities: SessionCapabilities{Title: &SessionTitleCapabilities{}},
	}}, nil
}

func (sessionTitleAgent) SetSessionTitle(_ context.Context, req SetSessionTitleRequest) (SetSessionTitleResponse, error) {
	return SetSessionTitleResponse{Title: strings.TrimSpace(req.Title), Meta: req.Meta}, nil
}

func TestStableSessionTitleConnection(t *testing.T) {
	for _, impl := range []Agent{sessionTitleAgent{}, minimalAgent{}} {
		a, b := net.Pipe()
		agent := NewAgentSideConnection(impl, a, a)
		client := NewClientSideConnection(nil, b, b)
		t.Cleanup(func() { _ = agent.Close() })
		t.Cleanup(func() { _ = client.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		t.Cleanup(cancel)

		reply, err := client.Initialize(ctx, InitializeRequest{ProtocolVersion: 1})
		_, supported := impl.(AgentSessionTitle)
		if err != nil || (reply.AgentCapabilities.SessionCapabilities.Title != nil) != supported {
			t.Fatalf("initialize: %+v, %v", reply, err)
		}
		title, err := client.SetSessionTitle(ctx, SetSessionTitleRequest{
			SessionId: "s", Title: "  Revised  ", Meta: map[string]json.RawMessage{"fixture": json.RawMessage("true")},
		})
		if !supported {
			var rpcErr *RequestError
			if !errors.As(err, &rpcErr) || rpcErr.Code != -32601 {
				t.Fatalf("unsupported setter: %v", err)
			}
			continue
		}
		if err != nil || title.Title != "Revised" || string(title.Meta["fixture"]) != "true" {
			t.Fatalf("set title: %+v, %v", title, err)
		}
	}
}

func TestStableSessionTitleCapabilityRecovery(t *testing.T) {
	for _, tc := range []struct {
		title   string
		present bool
	}{
		{`{}`, false},
		{`{"title":null}`, false},
		{`{"title":false}`, false},
		{`{"title":{}}`, true},
		{`{"title":{"_meta":false}}`, true},
	} {
		wire := `{"sessionCapabilities":` + tc.title + `}`
		var caps AgentCapabilities
		if err := json.Unmarshal([]byte(wire), &caps); err != nil || (caps.SessionCapabilities.Title != nil) != tc.present {
			t.Fatalf("%s: %+v, %v", wire, caps, err)
		}
	}
	var caps AgentCapabilities
	if err := json.Unmarshal([]byte(`{"sessionCapabilities":{"title":true,"list":{}}}`), &caps); err != nil ||
		caps.SessionCapabilities.Title != nil || caps.SessionCapabilities.List == nil {
		t.Fatalf("malformed title lost sibling capabilities: %+v, %v", caps, err)
	}
	var extended struct {
		SessionCapabilities
		Provider string `json:"provider"`
	}
	if err := json.Unmarshal([]byte(`{"title":{},"provider":"fixture"}`), &extended); err != nil ||
		extended.Title == nil || extended.Provider != "fixture" {
		t.Fatalf("embedded session capabilities: %+v, %v", extended, err)
	}
}
