package v2

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
)

type sessionTitleAgent struct{ alpha9Agent }

func (a *sessionTitleAgent) Initialize(ctx context.Context, req InitializeRequest) (InitializeResponse, error) {
	reply, err := a.alpha9Agent.Initialize(ctx, req)
	reply.Capabilities.Session = &SessionCapabilities{Title: &SessionTitleCapabilities{}}
	return reply, err
}

func (*sessionTitleAgent) SetSessionTitle(_ context.Context, req SetSessionTitleRequest) (SetSessionTitleResponse, error) {
	return SetSessionTitleResponse{Title: strings.TrimSpace(req.Title), Meta: req.Meta}, nil
}

func TestV2SessionTitleConnection(t *testing.T) {
	for _, impl := range []Agent{&sessionTitleAgent{}, &alpha9Agent{}} {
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
		_, supported := impl.(AgentSessionTitle)
		if err != nil || (reply.Capabilities.Session != nil && reply.Capabilities.Session.Title != nil) != supported {
			t.Fatalf("initialize: %+v, %v", reply, err)
		}
		title, err := client.SetSessionTitle(ctx, SetSessionTitleRequest{
			SessionId: "s", Title: "  Revised  ", Meta: map[string]json.RawMessage{"fixture": json.RawMessage("true")},
		})
		if !supported {
			var rpcErr *acp.RequestError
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

func TestUsageUpdateCounterPatches(t *testing.T) {
	for _, tc := range []struct {
		wire       string
		used, size NullableFieldState
	}{
		{`{}`, NullableFieldAbsent, NullableFieldAbsent},
		{`{"used":null}`, NullableFieldNull, NullableFieldAbsent},
		{`{"size":null}`, NullableFieldAbsent, NullableFieldNull},
		{`{"used":0,"size":18446744073709551615}`, NullableFieldValue, NullableFieldValue},
	} {
		var usage UsageUpdate
		if err := json.Unmarshal([]byte(tc.wire), &usage); err != nil || usage.UsedState() != tc.used || usage.SizeState() != tc.size {
			t.Fatalf("%s: %+v, %v", tc.wire, usage, err)
		}
		wire := `{"sessionUpdate":"usage_update"`
		if tc.wire != "{}" {
			wire += "," + tc.wire[1:len(tc.wire)-1]
		}
		wire += "}"
		var update SessionUpdate
		if err := json.Unmarshal([]byte(wire), &update); err != nil {
			t.Fatal(err)
		}
		if patch := update.UsageUpdate; patch == nil || patch.UsedState() != tc.used || patch.SizeState() != tc.size {
			t.Fatalf("union lost patch state for %s: %+v", wire, update)
		}
		for _, value := range []struct {
			input string
			data  any
		}{{tc.wire, usage}, {wire, update}} {
			encoded, err := json.Marshal(value.data)
			if err != nil || !jsonEqualForTest([]byte(value.input), encoded) {
				t.Fatalf("round trip got %s, want %s: %v", encoded, value.input, err)
			}
		}
	}
	var usage UsageUpdate
	for _, wire := range []string{`{"used":-1}`, `{"size":"0"}`, `{"size":1.5}`} {
		if err := json.Unmarshal([]byte(wire), &usage); err == nil {
			t.Fatalf("accepted invalid counter %s", wire)
		}
	}
	usage.SetUsed(0)
	usage.ClearSize()
	encoded, err := json.Marshal(usage)
	if err != nil || !jsonEqualForTest([]byte(`{"used":0,"size":null}`), encoded) {
		t.Fatalf("constructed patch: %s, %v", encoded, err)
	}
	usage.UnsetUsed()
	usage.UnsetSize()
	if usage.UsedState() != NullableFieldAbsent || usage.SizeState() != NullableFieldAbsent {
		t.Fatalf("unset counters: %+v", usage)
	}
}
