package v2

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
)

type repeatAgent struct {
	routedExperimentAgent
	initializes atomic.Int32
}

func (a *repeatAgent) Initialize(ctx context.Context, req InitializeRequest) (InitializeResponse, error) {
	a.initializes.Add(1)
	if req.Info.Name == "reject" {
		return InitializeResponse{}, acp.NewAuthRequired(nil)
	}
	return a.routedExperimentAgent.Initialize(ctx, req)
}

func TestAgentInitializeAdmissionFollowsReaderOrder(t *testing.T) {
	for _, first := range []string{AgentMethodSessionNew, AgentMethodInitialize} {
		t.Run(first, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			server, client := net.Pipe()
			defer func() { _ = server.Close(); _ = client.Close() }()
			_ = client.SetDeadline(time.Now().Add(5 * time.Second))
			app := &repeatAgent{}
			peer := &AgentSideConnection{agent: app}
			paused, resume := make(chan struct{}), make(chan struct{})
			conn, err := acp.NewUnstartedConnection(func(ctx context.Context, method string, raw json.RawMessage) (any, *acp.RequestError) {
				info, _ := acp.InboundInfoFromContext(ctx)
				if method == first && string(info.RequestID) == "2" {
					close(paused)
					select {
					case <-resume:
					case <-ctx.Done():
						return nil, acp.NewInternalError(nil)
					}
				}
				return peer.handle(ctx, method, raw)
			}, server, server, protocolConnectionOptions(acp.ConnectionOptions{MaxHandlerConcurrency: 2}))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			peer.conn = conn
			conn.SetInboundAdmission(peer.admit)
			conn.Start()
			reader := bufio.NewReader(client)
			initialize := func(id int) string {
				return strings.Replace(v2InitializeLine, `"id":1`, fmt.Sprintf(`"id":%d`, id), 1)
			}
			session := func(id int) string {
				return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"session/new","params":{"cwd":"/tmp"}}`, id)
			}
			sendLine(t, client, initialize(1))
			if line := readLine(t, reader); !strings.Contains(line, `"protocolVersion":2`) {
				t.Fatal(line)
			}
			earlier, later, result := session(2), initialize(3), `"sessionId":"v2"`
			calls := int32(1)
			if first == AgentMethodInitialize {
				earlier, later, result = initialize(2), session(3), `"protocolVersion":2`
				calls = 2
			}
			sendLine(t, client, earlier)
			select {
			case <-paused:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			sendLine(t, client, later)
			checkRPCError(t, reader, "3", -32600)
			close(resume)
			if line := readLine(t, reader); !strings.Contains(line, result) || app.initializes.Load() != calls {
				t.Fatalf("earlier request: %s, initialize calls: %d", line, app.initializes.Load())
			}
		})
	}
}

func TestAgentFailedRepeatPreservesInitialization(t *testing.T) {
	server, client := net.Pipe()
	defer func() { _ = server.Close(); _ = client.Close() }()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	app := &repeatAgent{}
	peer, err := NewAgentSideConnection(app, server, server)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = peer.Close() }()
	reader := bufio.NewReader(client)
	for id := 1; id <= 2; id++ {
		sendLine(t, client, strings.Replace(v2InitializeLine, `"id":1`, fmt.Sprintf(`"id":%d`, id), 1))
		if line := readLine(t, reader); !strings.Contains(line, `"protocolVersion":2`) {
			t.Fatal(line)
		}
	}
	sendLine(t, client, `{"jsonrpc":"2.0","id":3,"method":"initialize","params":{"protocolVersion":2}}`)
	checkRPCError(t, reader, "3", -32602)
	sendLine(t, client, `{"jsonrpc":"2.0","id":4,"method":"initialize","params":{"protocolVersion":1}}`)
	checkRPCError(t, reader, "4", -32022)
	sendLine(t, client, `{"jsonrpc":"2.0","id":5,"method":"initialize","params":{"protocolVersion":2,"info":{"name":"reject","version":"1"}}}`)
	checkRPCError(t, reader, "5", -32000)
	sendLine(t, client, strings.Replace(v2InitializeLine, `"id":1`, `"id":6`, 1))
	if line := readLine(t, reader); !strings.Contains(line, `"protocolVersion":2`) || app.initializes.Load() != 4 {
		t.Fatalf("repeat after failures: %s, initialize calls: %d", line, app.initializes.Load())
	}
	sendLine(t, client, `{"jsonrpc":"2.0","id":7,"method":"initialize","params":{"protocolVersion":2,"info":{"name":"reject","version":"1"}}}`)
	checkRPCError(t, reader, "7", -32000)
	sendLine(t, client, `{"jsonrpc":"2.0","id":8,"method":"session/new","params":{"cwd":"/tmp"}}`)
	if line := readLine(t, reader); !strings.Contains(line, `"sessionId":"v2"`) {
		t.Fatal(line)
	}
}

func TestClientNegotiationValidatesBeforePublishing(t *testing.T) {
	const v1 = `{"protocolVersion":1,"agentCapabilities":{"loadSession":true},"future":{"value":9007199254740993}}`
	const v2 = `{"protocolVersion":2,"info":{"name":"agent","version":"1"}}`
	for _, tc := range []struct {
		name, result string
		offer, want  ProtocolVersion
	}{
		{name: "malformed v1", offer: 2, result: `{"protocolVersion":1,"agentCapabilities":"invalid"}`},
		{name: "valid v1 with unknown fields", offer: 2, result: v1, want: 1},
		{name: "v1 above offer", offer: 0, result: v1},
		{name: "v2 above offer", offer: 1, result: v2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			server, client := net.Pipe()
			defer func() { _ = server.Close(); _ = client.Close() }()
			_ = server.SetDeadline(time.Now().Add(5 * time.Second))
			conn := acp.NewConnection(nil, client, client)
			defer func() { _ = conn.Close() }()
			peer := NewClientSideConnectionView(conn, &loopbackClient{})
			request := testInitializeRequest()
			request.ProtocolVersion = tc.offer
			done := make(chan error, 1)
			var response, delivered NegotiatedInitializeResponse
			var deliveries int
			go func() {
				var err error
				response, err = peer.Negotiate(ctx, request, func(result NegotiatedInitializeResponse) error {
					delivered = result
					deliveries++
					return nil
				})
				done <- err
			}()
			reader := bufio.NewReader(server)
			readLine(t, reader)
			sendLine(t, server, `{"jsonrpc":"2.0","id":1,"result":`+tc.result+`}`)
			err := <-done
			if tc.want == 0 {
				if err == nil || peer.ProtocolVersion() != 0 || deliveries != 0 || response.V1 != nil || response.V2 != nil {
					t.Fatalf("invalid result committed version %d or was delivered %d times: %v", peer.ProtocolVersion(), deliveries, err)
				}
			} else if err != nil || peer.ProtocolVersion() != tc.want || deliveries != 1 ||
				!bytes.Equal(response.V1, []byte(tc.result)) || !bytes.Equal(delivered.V1, []byte(tc.result)) {
				t.Fatalf("stable result changed: response=%s delivered=%s version=%d err=%v", response.V1, delivered.V1, peer.ProtocolVersion(), err)
			}
			sendLine(t, server, `[{"jsonrpc":"2.0","id":1.5,"method":"_test"}]`)
			if line := readLine(t, reader); !strings.HasPrefix(line, "[") || !strings.Contains(line, `"id":1.5`) {
				t.Fatalf("negotiation changed stable transport rules: %s", line)
			}
		})
	}
}

func TestAgentLateInitializeRejectsBeforeParsingParams(t *testing.T) {
	server, client := net.Pipe()
	defer func() { _ = server.Close(); _ = client.Close() }()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	app := &repeatAgent{}
	peer, err := NewAgentSideConnection(app, server, server)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = peer.Close() }()
	reader := bufio.NewReader(client)
	cases := []struct {
		params string
		code   int
	}{
		{`{"protocolVersion":1}`, -32022},
		{`{"protocolVersion":2}`, -32602},
		{`{"protocolVersion":"2"}`, -32602},
	}
	for i, tc := range cases {
		sendLine(t, client, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"initialize","params":%s}`, i+10, tc.params))
		checkRPCError(t, reader, fmt.Sprint(i+10), tc.code)
	}
	sendLine(t, client, v2InitializeLine)
	if line := readLine(t, reader); !strings.Contains(line, `"protocolVersion":2`) {
		t.Fatal(line)
	}
	sendLine(t, client, `{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/tmp"}}`)
	if line := readLine(t, reader); !strings.Contains(line, `"sessionId":"v2"`) {
		t.Fatal(line)
	}
	for i, tc := range cases {
		sendLine(t, client, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"initialize","params":%s}`, i+20, tc.params))
		checkRPCError(t, reader, fmt.Sprint(i+20), -32600)
	}
	if app.initializes.Load() != 1 {
		t.Fatalf("initialize calls = %d", app.initializes.Load())
	}
}
