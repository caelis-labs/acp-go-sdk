package v2

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
)

const v2InitializeLine = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":2,"info":{"name":"peer","version":"1"}}}`

func TestMixedAgentIgnoresOrRejectsPreludeWithoutChoosingVersion(t *testing.T) {
	server, client := net.Pipe()
	defer func() { _ = server.Close(); _ = client.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	ready := make(chan NegotiatedAgentConnection, 1)
	go func() {
		peer, _ := NegotiateAgentStdio(ctx, routedStableAgent{}, &routedExperimentAgent{}, server, server, acp.ConnectionOptions{})
		ready <- peer
	}()
	reader := bufio.NewReader(client)
	sendLine(t, client, `{"jsonrpc":"2.0","method":"initialize","params":{"protocolVersion":2,"info":{"name":"peer","version":"1"}}}`)
	sendLine(t, client, `{"jsonrpc":"2.0","id":919,"result":{"protocolVersion":2,"info":{"name":"peer","version":"1"}}}`)
	cases := []struct {
		line, id string
		code     int
	}{
		{`{"jsonrpc":"1.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`, "null", -32600},
		{`{"jsonrpc":"2.0","id":1,"method":"initialize","result":{},"params":{"protocolVersion":1}}`, "null", -32600},
		{`{"jsonrpc":"2.0","id":1,"method":"initialize","error":null,"params":{"protocolVersion":1}}`, "null", -32600},
		{`{"jsonrpc":"2.0","id":"early","method":"session/new","params":{"cwd":"/tmp"}}`, `"early"`, -32600},
		{`{"jsonrpc":"2.0","id":null,"method":"initialize","params":{"protocolVersion":2,"info":{"name":"peer","version":"1"}}}`, "null", -32600},
		{`{"jsonrpc":"2.0","id":17,"method":"initialize","params":{"protocolVersion":2}}`, "17", -32602},
		{"[" + v2InitializeLine + "]", "null", -32600},
	}
	for _, tc := range cases {
		sendLine(t, client, tc.line)
		checkRPCError(t, reader, tc.id, tc.code)
	}
	// If any previous v2 attempt selected a route, the stable offer fails.
	sendLine(t, client, `{"jsonrpc":"2.0","id":"stable","method":"initialize","params":{"protocolVersion":1}}`)
	line := readLine(t, reader)
	if !strings.Contains(line, `"protocolVersion":1`) {
		t.Fatal(line)
	}
	select {
	case peer := <-ready:
		if peer.V1 == nil || peer.V2 != nil {
			t.Fatalf("selected %+v", peer)
		}
		defer func() { _ = peer.V1.Close() }()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

type observedWrite struct {
	line string
	done chan error
}

type controlledHandshakeWriter struct {
	ctx    context.Context
	writes chan observedWrite
}

func (w controlledHandshakeWriter) Write(p []byte) (int, error) {
	event := observedWrite{line: string(p), done: make(chan error, 1)}
	select {
	case w.writes <- event:
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
	select {
	case err := <-event.done:
		if err != nil {
			return 0, err
		}
		return len(p), nil
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
}

type observedHandshakeAgent struct {
	routedExperimentAgent
	sessions    atomic.Int32
	initStarted chan struct{}
	finishInit  chan struct{}
}

func (a *observedHandshakeAgent) Initialize(ctx context.Context, req InitializeRequest) (InitializeResponse, error) {
	close(a.initStarted)
	select {
	case <-a.finishInit:
		return a.routedExperimentAgent.Initialize(ctx, req)
	case <-ctx.Done():
		return InitializeResponse{}, ctx.Err()
	}
}

func (a *observedHandshakeAgent) NewSession(ctx context.Context, req NewSessionRequest) (NewSessionResponse, error) {
	a.sessions.Add(1)
	return a.routedExperimentAgent.NewSession(ctx, req)
}

func TestAgentCommitsOnlyAfterInitializeWrite(t *testing.T) {
	for _, failWrite := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail-write=%t", failWrite), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			input, client := io.Pipe()
			defer func() { _ = client.Close() }()
			writer := controlledHandshakeWriter{ctx: ctx, writes: make(chan observedWrite)}
			app := &observedHandshakeAgent{initStarted: make(chan struct{}), finishInit: make(chan struct{})}
			peer := &AgentSideConnection{agent: app}
			conn, err := acp.NewUnstartedConnection(peer.handle, writer, input, protocolConnectionOptions(acp.ConnectionOptions{MaxHandlerConcurrency: 1}))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			peer.conn = conn
			admissions := make(chan struct{}, 2)
			conn.SetInboundAdmission(func(ctx context.Context, method string, params json.RawMessage, kind acp.InboundKind) (context.Context, *acp.RequestError) {
				if method == AgentMethodSessionNew {
					admissions <- struct{}{}
				}
				return peer.admit(ctx, method, params, kind)
			})
			conn.Start()
			sendLine(t, client, v2InitializeLine)
			select {
			case <-app.initStarted:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			sendLine(t, client, `{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/tmp"}}`)
			rejected := awaitWrite(t, writer)
			assertRPCError(t, rejected.line, "2", -32600)
			rejected.done <- nil
			<-admissions
			close(app.finishInit)
			response := awaitWrite(t, writer)
			if !strings.Contains(response.line, `"protocolVersion":2`) {
				t.Fatal(response.line)
			}
			sendLine(t, client, `{"jsonrpc":"2.0","id":3,"method":"session/new","params":{"cwd":"/tmp"}}`)
			select {
			case <-admissions:
				if app.sessions.Load() != 0 {
					t.Fatal("Session executed during the initialize write")
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if failWrite {
				failure := errors.New("fixture initialize write failed")
				response.done <- failure
				if err := conn.Wait(ctx); !errors.Is(err, failure) {
					t.Fatalf("wait: %v", err)
				}
				if selected := peer.selectedVersion(); selected != 0 || app.sessions.Load() != 0 {
					t.Fatalf("failed write selected %d, sessions %d", selected, app.sessions.Load())
				}
				return
			}
			response.done <- nil
			opened := awaitWrite(t, writer)
			if !strings.Contains(opened.line, `"sessionId":"v2"`) || app.sessions.Load() != 1 {
				t.Fatalf("later session: %s, calls %d", opened.line, app.sessions.Load())
			}
			opened.done <- nil
		})
	}
}

func TestClientCommitsAtMatchedResponseBeforeNextFrame(t *testing.T) {
	server, stream := net.Pipe()
	defer func() { _ = server.Close(); _ = stream.Close() }()
	_ = server.SetDeadline(time.Now().Add(5 * time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := acp.NewConnection(nil, stream, stream)
	defer func() { _ = conn.Close() }()
	peer := NewClientSideConnectionView(conn, &loopbackClient{})
	reader := bufio.NewReader(server)
	const good = `{"protocolVersion":2,"info":{"name":"peer","version":"1"}}`
	done := make(chan error, 1)
	go func() {
		_, err := peer.Negotiate(ctx, testInitializeRequest(), nil)
		done <- err
	}()
	readLine(t, reader)
	sendLine(t, server, `{"jsonrpc":"2.0","id":99,"result":`+good+`}`)
	const batch = `[{"jsonrpc":"2.0","id":1.5,"method":"_test"}]`
	sendLine(t, server, batch)
	if line := readLine(t, reader); !strings.HasPrefix(line, "[") {
		t.Fatalf("unmatched result selected v2: %s", line)
	}
	sendLine(t, server, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":2}}`)
	if err := <-done; err == nil || peer.ProtocolVersion() != 0 {
		t.Fatalf("malformed result selected v2: %v", err)
	}

	go func() {
		_, err := peer.Negotiate(ctx, testInitializeRequest(), nil)
		done <- err
	}()
	readLine(t, reader)
	sendLine(t, server, `[{"jsonrpc":"2.0","id":2,"result":`+good+`}]`)
	if err := <-done; err == nil || peer.ProtocolVersion() != 0 {
		t.Fatalf("batched v2 result selected v2: %v", err)
	}

	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		_, err := peer.Negotiate(ctx, testInitializeRequest(), func(NegotiatedInitializeResponse) error {
			close(entered)
			<-release
			return nil
		})
		done <- err
	}()
	readLine(t, reader)
	firstRead := make(chan error, 1)
	go func() {
		_, err := io.WriteString(server, `{"jsonrpc":"2.0","id":3,"result":`+good+"}\n"+batch+"\n"+`{"jsonrpc":"2.0","id":1.5,"method":"_test"}`+"\n")
		firstRead <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkRPCError(t, reader, "null", -32600)
	checkRPCError(t, reader, "null", -32600)
	if err := <-firstRead; err != nil || peer.ProtocolVersion() != 2 {
		t.Fatalf("transport: %v, version %d", err, peer.ProtocolVersion())
	}
}

func TestMixedStableInitializeBatchCommitsBeforeFollowingBatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	input, client := io.Pipe()
	defer func() { _ = client.Close() }()
	writer := controlledHandshakeWriter{ctx: ctx, writes: make(chan observedWrite)}
	ready := make(chan NegotiatedAgentConnection, 1)
	go func() {
		peer, _ := NegotiateAgentStdio(ctx, routedStableAgent{}, &routedExperimentAgent{}, writer, input, acp.ConnectionOptions{})
		ready <- peer
	}()
	sendLine(t, client, `[{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}},{"jsonrpc":"2.0","id":2,"method":"_unknown"}]`)
	first := awaitWrite(t, writer)
	assertBatch := func(line string, want int) []json.RawMessage {
		t.Helper()
		var entries []json.RawMessage
		if err := json.Unmarshal([]byte(line), &entries); err != nil || len(entries) != want {
			t.Fatalf("response = %s, want batch of %d entries", line, want)
		}
		return entries
	}
	entries := assertBatch(first.line, 2)
	if !strings.Contains(string(entries[0]), `"protocolVersion":1`) {
		t.Fatal(string(entries[0]))
	}
	assertRPCError(t, string(entries[1]), "2", -32600)
	sendLine(t, client, `[{"jsonrpc":"2.0","id":3,"method":"_unknown"}]`)
	first.done <- nil
	next := awaitWrite(t, writer)
	assertRPCError(t, string(assertBatch(next.line, 1)[0]), "3", -32601)
	next.done <- nil
	select {
	case selected := <-ready:
		if selected.V1 == nil {
			t.Fatal("stable route was not selected")
		}
		_ = selected.V1.Close()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestStableWireParityDirectAndMixed(t *testing.T) {
	const limit = 192
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`
	// The same batch retains raw null, fractional and large numeric IDs, and
	// its invalid entry still receives one response in the same response array.
	batch := `[{"jsonrpc":"2.0","id":1.5,"method":"_unknown"},{"jsonrpc":"2.0","id":9223372036854775808,"method":"_unknown"},{"jsonrpc":"2.0","id":null,"method":"_unknown"},false]`
	for _, width := range []int{limit - 1, limit, limit + 1} {
		for _, first := range []bool{true, false} {
			t.Run(fmt.Sprintf("width=%d/initial=%t", width, first), func(t *testing.T) {
				pad := func(line string) string { return line + strings.Repeat(" ", width-len(line)-1) }
				exchange := func(mixed bool) ([]string, error) {
					server, client := net.Pipe()
					defer func() { _ = server.Close(); _ = client.Close() }()
					_ = client.SetDeadline(time.Now().Add(5 * time.Second))
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					done := make(chan error, 1)
					go func() {
						var experimental Agent
						if mixed {
							experimental = &routedExperimentAgent{}
						}
						peer, err := NegotiateAgentStdio(ctx, routedStableAgent{}, experimental, server, server, acp.ConnectionOptions{MaxFrameSize: limit})
						if err == nil {
							defer func() { _ = peer.V1.Close() }()
							err = peer.V1.Wait(ctx)
						} else {
							_ = server.Close()
						}
						done <- err
					}()
					reader := bufio.NewReader(client)
					initial := init
					if first {
						initial = pad(init)
					}
					var result []string
					writeErr := func(line string) error {
						_, err := io.WriteString(client, line+"\n")
						return err
					}
					if err := writeErr(initial); err == nil && (!first || width <= limit) {
						result = append(result, readLine(t, reader))
						sendLine(t, client, batch)
						result = append(result, readLine(t, reader))
						if !first {
							message := pad(`{"jsonrpc":"2.0","id":"boundary","method":"_unknown"}`)
							if err := writeErr(message); err == nil && width <= limit {
								result = append(result, readLine(t, reader))
							}
						}
					}
					_ = client.Close()
					select {
					case err := <-done:
						return result, err
					case <-ctx.Done():
						t.Fatal(ctx.Err())
						return nil, ctx.Err()
					}
				}
				direct, directErr := exchange(false)
				combined, combinedErr := exchange(true)
				if !bytes.Equal([]byte(strings.Join(direct, "\n")), []byte(strings.Join(combined, "\n"))) {
					t.Fatalf("stable replies differ:\n%q\n%q", direct, combined)
				}
				for _, err := range []error{directErr, combinedErr} {
					if errors.Is(err, acp.ErrFrameTooLarge) != (width > limit) {
						t.Fatalf("newline-inclusive boundary %d: %v", width, err)
					}
				}
			})
		}
	}
}

func sendLine(t *testing.T, w io.Writer, line string) {
	t.Helper()
	if _, err := io.WriteString(w, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

func readLine(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func checkRPCError(t *testing.T, r *bufio.Reader, id string, code int) {
	t.Helper()
	assertRPCError(t, readLine(t, r), id, code)
}

func assertRPCError(t *testing.T, line, id string, code int) {
	t.Helper()
	var msg struct {
		ID    json.RawMessage   `json:"id"`
		Error *acp.RequestError `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &msg); err != nil || string(msg.ID) != id || msg.Error == nil || msg.Error.Code != code {
		t.Fatalf("response = %s, want id %s and code %d", line, id, code)
	}
}

func awaitWrite(t *testing.T, w controlledHandshakeWriter) observedWrite {
	t.Helper()
	select {
	case write := <-w.writes:
		return write
	case <-w.ctx.Done():
		t.Fatal(w.ctx.Err())
		return observedWrite{}
	}
}
