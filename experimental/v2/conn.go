package v2

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"

	acp "github.com/caelis-labs/acp-go-sdk"
)

// protocolConnectionOptions enforces v2 envelopes without weakening a caller's
// additional request ID admission predicate.
func protocolConnectionOptions(opts acp.ConnectionOptions) acp.ConnectionOptions {
	opts.RejectBatch = true
	accept := opts.AcceptRequestID
	opts.AcceptRequestID = func(raw json.RawMessage) bool { return IsValidRequestID(raw) && (accept == nil || accept(raw)) }
	return opts
}

// AgentSideConnection is the experimental v2 agent view of a connection.
type AgentSideConnection struct {
	initialization
	conn  *acp.Connection
	agent Agent
}

// ClientSideConnection is the experimental v2 client view of a connection.
type ClientSideConnection struct {
	conn    *acp.Connection
	client  Client
	version atomic.Uint32
}

// NewAgentSideConnection binds a v2 Agent to a JSON-RPC connection.
func NewAgentSideConnection(agent Agent, peerInput io.Writer, peerOutput io.Reader) (*AgentSideConnection, error) {
	return NewAgentSideConnectionWithOptions(agent, peerInput, peerOutput, acp.ConnectionOptions{})
}

// NewAgentSideConnectionWithOptions creates a bounded v2 agent-side connection.
func NewAgentSideConnectionWithOptions(agent Agent, peerInput io.Writer, peerOutput io.Reader, opts acp.ConnectionOptions) (*AgentSideConnection, error) {
	opts = protocolConnectionOptions(opts)
	asc := &AgentSideConnection{agent: agent}
	conn, err := acp.NewUnstartedConnection(asc.handle, peerInput, peerOutput, opts)
	if err != nil {
		return nil, err
	}
	asc.conn = conn
	conn.SetInboundAdmission(asc.admit)
	conn.Start()
	return asc, nil
}

// NewClientSideConnection binds a v2 Client to a JSON-RPC connection.
func NewClientSideConnection(client Client, peerInput io.Writer, peerOutput io.Reader) (*ClientSideConnection, error) {
	return NewClientSideConnectionWithOptions(client, peerInput, peerOutput, acp.ConnectionOptions{})
}

// NewClientSideConnectionWithOptions creates a bounded v2 client-side connection.
func NewClientSideConnectionWithOptions(client Client, peerInput io.Writer, peerOutput io.Reader, opts acp.ConnectionOptions) (*ClientSideConnection, error) {
	opts = protocolConnectionOptions(opts)
	csc := &ClientSideConnection{client: client}
	conn, err := acp.NewUnstartedConnection(csc.Handle, peerInput, peerOutput, opts)
	if err != nil {
		return nil, err
	}
	csc.conn = conn
	conn.Start()
	return csc, nil
}

// NewClientSideConnectionView binds the v2 Client dispatcher and outbound methods
// to an existing connection. The connection owner selects the protocol and
// routes v2 methods to Handle.
func NewClientSideConnectionView(conn *acp.Connection, client Client) *ClientSideConnection {
	return &ClientSideConnection{conn: conn, client: client}
}

func (c *AgentSideConnection) Done() <-chan struct{} { return c.conn.Done() }
func (c *AgentSideConnection) Close() error          { return c.conn.Close() }
func (c *AgentSideConnection) Wait(ctx context.Context) error {
	return c.conn.Wait(ctx)
}
func (c *AgentSideConnection) Err() error { return c.conn.Err() }
func (c *AgentSideConnection) SetLogger(l *slog.Logger) {
	c.conn.SetLogger(l)
}

func (c *ClientSideConnection) Done() <-chan struct{} { return c.conn.Done() }
func (c *ClientSideConnection) Close() error          { return c.conn.Close() }
func (c *ClientSideConnection) Wait(ctx context.Context) error {
	return c.conn.Wait(ctx)
}
func (c *ClientSideConnection) Err() error { return c.conn.Err() }
func (c *ClientSideConnection) SetLogger(l *slog.Logger) {
	c.conn.SetLogger(l)
}

func (c *AgentSideConnection) SessionUpdate(ctx context.Context, params UpdateSessionNotification) error {
	return c.conn.SendNotification(ctx, ClientMethodSessionUpdate, params)
}

func (c *AgentSideConnection) RequestPermission(ctx context.Context, params RequestPermissionRequest) (RequestPermissionResponse, error) {
	return acp.SendRequest[RequestPermissionResponse](c.conn, ctx, ClientMethodSessionRequestPermission, params)
}

func (c *ClientSideConnection) Initialize(ctx context.Context, params InitializeRequest) (InitializeResponse, error) {
	response, err := c.negotiate(ctx, params, false, nil)
	if err != nil {
		return InitializeResponse{}, err
	}
	return *response.V2, nil
}

func (c *ClientSideConnection) NewSession(ctx context.Context, params NewSessionRequest) (NewSessionResponse, error) {
	return acp.SendRequest[NewSessionResponse](c.conn, ctx, AgentMethodSessionNew, params)
}

func (c *ClientSideConnection) ResumeSession(ctx context.Context, params ResumeSessionRequest) (ResumeSessionResponse, error) {
	return acp.SendRequest[ResumeSessionResponse](c.conn, ctx, AgentMethodSessionResume, params)
}

func (c *ClientSideConnection) ListSessions(ctx context.Context, params ListSessionsRequest) (ListSessionsResponse, error) {
	return acp.SendRequest[ListSessionsResponse](c.conn, ctx, AgentMethodSessionList, params)
}

func (c *ClientSideConnection) CloseSession(ctx context.Context, params CloseSessionRequest) (CloseSessionResponse, error) {
	return acp.SendRequest[CloseSessionResponse](c.conn, ctx, AgentMethodSessionClose, params)
}

func (c *ClientSideConnection) Prompt(ctx context.Context, params PromptRequest) (PromptResponse, error) {
	if err := params.Validate(); err != nil {
		return PromptResponse{}, acp.NewInvalidParams(map[string]any{"error": err.Error()})
	}
	return acp.SendRequest[PromptResponse](c.conn, ctx, AgentMethodSessionPrompt, params)
}

// PreparePrompt validates a prompt and separates transport dispatch from
// waiting for its insertion response. The caller owns the resulting request.
func (c *ClientSideConnection) PreparePrompt(params PromptRequest) (*acp.PreparedRequest[PromptResponse], error) {
	if err := params.Validate(); err != nil {
		return nil, acp.NewInvalidParams(map[string]any{"error": err.Error()})
	}
	return acp.PrepareRequest[PromptResponse](c.conn, AgentMethodSessionPrompt, params)
}

// ResumeSessionWithResponseHook runs hook in the ordered response stream.
func (c *ClientSideConnection) ResumeSessionWithResponseHook(ctx context.Context, params ResumeSessionRequest, hook func(context.Context, ResumeSessionResponse) error) (ResumeSessionResponse, error) {
	return acp.SendRequestWithResponseHook(c.conn, ctx, AgentMethodSessionResume, params, hook)
}

func (c *ClientSideConnection) CancelToolCall(ctx context.Context, params CancelToolCallRequest) (CancelToolCallResponse, error) {
	return acp.SendRequest[CancelToolCallResponse](c.conn, ctx, AgentMethodToolCallCancel, params)
}

func (c *ClientSideConnection) CancelTerminal(ctx context.Context, params CancelTerminalRequest) (CancelTerminalResponse, error) {
	return acp.SendRequest[CancelTerminalResponse](c.conn, ctx, AgentMethodTerminalCancel, params)
}

func (c *ClientSideConnection) Cancel(ctx context.Context, params CancelSessionNotification) error {
	return c.conn.SendNotification(ctx, AgentMethodSessionCancel, params)
}

func (c *ClientSideConnection) LoginAuth(ctx context.Context, params LoginAuthRequest) (LoginAuthResponse, error) {
	return acp.SendRequest[LoginAuthResponse](c.conn, ctx, AgentMethodAuthLogin, params)
}

func (c *ClientSideConnection) LogoutAuth(ctx context.Context, params LogoutAuthRequest) (LogoutAuthResponse, error) {
	return acp.SendRequest[LogoutAuthResponse](c.conn, ctx, AgentMethodAuthLogout, params)
}

// AuthStatus queries an Agent that advertised auth.status during initialization.
func (c *ClientSideConnection) AuthStatus(ctx context.Context, params AuthStatusRequest) (AuthStatusResponse, error) {
	return acp.SendRequest[AuthStatusResponse](c.conn, ctx, AgentMethodAuthStatus, params)
}

// AuthStatusUpdate sends the connection-wide status after initialization when the Agent advertised auth.status.
func (c *AgentSideConnection) AuthStatusUpdate(ctx context.Context, params AuthStatusUpdateNotification) error {
	return c.conn.SendNotification(ctx, ClientMethodAuthStatusUpdate, params)
}

func (c *ClientSideConnection) DeleteSession(ctx context.Context, params DeleteSessionRequest) (DeleteSessionResponse, error) {
	return acp.SendRequest[DeleteSessionResponse](c.conn, ctx, AgentMethodSessionDelete, params)
}

// SessionOptions queries a session configuration snapshot from an Agent that advertised session.options.
func (c *ClientSideConnection) SessionOptions(ctx context.Context, params SessionOptionsRequest) (SessionOptionsResponse, error) {
	return acp.SendRequest[SessionOptionsResponse](c.conn, ctx, AgentMethodSessionOptions, params)
}

// SetSessionTitle sets the title of a session on an Agent that advertised session.title.
func (c *ClientSideConnection) SetSessionTitle(ctx context.Context, params SetSessionTitleRequest) (SetSessionTitleResponse, error) {
	return acp.SendRequest[SetSessionTitleResponse](c.conn, ctx, AgentMethodSessionSetTitle, params)
}

func (c *ClientSideConnection) SetSessionConfigOption(ctx context.Context, params SetSessionConfigOptionRequest) (SetSessionConfigOptionResponse, error) {
	return acp.SendRequest[SetSessionConfigOptionResponse](c.conn, ctx, AgentMethodSessionSetConfigOption, params)
}

func (c *AgentSideConnection) CreateElicitation(ctx context.Context, params CreateElicitationRequest) (CreateElicitationResponse, error) {
	return acp.SendRequest[CreateElicitationResponse](c.conn, ctx, ClientMethodElicitationCreate, params)
}

func (c *AgentSideConnection) CompleteElicitation(ctx context.Context, params CompleteElicitationNotification) error {
	return c.conn.SendNotification(ctx, ClientMethodElicitationComplete, params)
}

func (a *AgentSideConnection) handle(ctx context.Context, method string, params json.RawMessage) (any, *acp.RequestError) {
	if err := validateRequestID(ctx); err != nil {
		return nil, err
	}
	switch method {
	case AgentMethodInitialize:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		return a.initialize(ctx)
	case AgentMethodSessionNew:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[NewSessionRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := a.agent.NewSession(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodSessionPrompt:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[PromptRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := a.agent.Prompt(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodToolCallCancel:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[CancelToolCallRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		canceller, ok := a.agent.(AgentToolCallCancel)
		if !ok {
			return nil, acp.NewInvalidParams(nil)
		}
		resp, err := canceller.CancelToolCall(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodTerminalCancel:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[CancelTerminalRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		canceller, ok := a.agent.(AgentTerminalCancel)
		if !ok {
			return nil, acp.NewInvalidParams(nil)
		}
		resp, err := canceller.CancelTerminal(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodSessionCancel:
		if err := requireInboundKind(ctx, acp.InboundNotification, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[CancelSessionNotification](params)
		if reqErr != nil {
			return nil, reqErr
		}
		if err := a.agent.Cancel(ctx, req); err != nil {
			return nil, toRequestError(err)
		}
		return nil, nil
	case AgentMethodSessionResume:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		resumer, ok := a.agent.(AgentSessionResumer)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		req, reqErr := decodeParams[ResumeSessionRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := resumer.ResumeSession(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodSessionList:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		lister, ok := a.agent.(AgentSessionLister)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		req, reqErr := decodeParams[ListSessionsRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := lister.ListSessions(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodSessionClose:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		closer, ok := a.agent.(AgentSessionCloser)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		req, reqErr := decodeParams[CloseSessionRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := closer.CloseSession(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodSessionDelete:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		deleter, ok := a.agent.(AgentSessionDeleter)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		req, reqErr := decodeParams[DeleteSessionRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := deleter.DeleteSession(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodSessionOptions:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		optionsProvider, ok := a.agent.(AgentSessionOptions)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		req, reqErr := decodeParams[SessionOptionsRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := optionsProvider.SessionOptions(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodSessionSetTitle:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		titleSetter, ok := a.agent.(AgentSessionTitle)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		req, reqErr := decodeParams[SetSessionTitleRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := titleSetter.SetSessionTitle(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodAuthLogin:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[LoginAuthRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := a.agent.LoginAuth(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodAuthLogout:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[LogoutAuthRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := a.agent.LogoutAuth(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodAuthStatus:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[AuthStatusRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		status, ok := a.agent.(AgentAuthStatus)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		resp, err := status.AuthStatus(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case AgentMethodSessionSetConfigOption:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		cfg, ok := a.agent.(AgentSessionConfig)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		req, reqErr := decodeParams[SetSessionConfigOptionRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := cfg.SetSessionConfigOption(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	default:
		return nil, acp.NewMethodNotFound(method)
	}
}

// Handle dispatches an inbound v2 Client method.
func (c *ClientSideConnection) Handle(ctx context.Context, method string, params json.RawMessage) (any, *acp.RequestError) {
	if err := validateRequestID(ctx); err != nil {
		return nil, err
	}
	switch method {
	case ClientMethodAuthStatusUpdate:
		if err := requireInboundKind(ctx, acp.InboundNotification, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[AuthStatusUpdateNotification](params)
		if reqErr != nil {
			return nil, reqErr
		}
		status, ok := c.client.(ClientAuthStatusUpdate)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		if err := status.AuthStatusUpdate(ctx, req); err != nil {
			return nil, toRequestError(err)
		}
		return nil, nil
	case ClientMethodSessionUpdate:
		if err := requireInboundKind(ctx, acp.InboundNotification, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[UpdateSessionNotification](params)
		if reqErr != nil {
			return nil, reqErr
		}
		if err := c.client.SessionUpdate(ctx, req); err != nil {
			return nil, toRequestError(err)
		}
		return nil, nil
	case ClientMethodSessionRequestPermission:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		req, reqErr := decodeParams[RequestPermissionRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := c.client.RequestPermission(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil

	case ClientMethodElicitationCreate:
		if err := requireInboundKind(ctx, acp.InboundRequest, method); err != nil {
			return nil, err
		}
		client, ok := c.client.(ClientElicitation)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		req, reqErr := decodeParams[CreateElicitationRequest](params)
		if reqErr != nil {
			return nil, reqErr
		}
		resp, err := client.CreateElicitation(ctx, req)
		if err != nil {
			return nil, toRequestError(err)
		}
		return resp, nil
	case ClientMethodElicitationComplete:
		if err := requireInboundKind(ctx, acp.InboundNotification, method); err != nil {
			return nil, err
		}
		client, ok := c.client.(ClientElicitationCompletion)
		if !ok {
			return nil, acp.NewMethodNotFound(method)
		}
		req, reqErr := decodeParams[CompleteElicitationNotification](params)
		if reqErr != nil {
			return nil, reqErr
		}
		if err := client.CompleteElicitation(ctx, req); err != nil {
			return nil, toRequestError(err)
		}
		return nil, nil

	default:
		return nil, acp.NewMethodNotFound(method)
	}
}

type validator interface {
	Validate() error
}

func decodeParams[T any](params json.RawMessage) (T, *acp.RequestError) {
	var value T
	if len(bytes.TrimSpace(params)) == 0 || bytes.Equal(bytes.TrimSpace(params), []byte("null")) {
		params = json.RawMessage(`{}`)
	}
	if err := json.Unmarshal(params, &value); err != nil {
		return value, acp.NewInvalidParams(map[string]any{"error": err.Error()})
	}
	if v, ok := any(&value).(validator); ok {
		if err := v.Validate(); err != nil {
			return value, acp.NewInvalidParams(map[string]any{"error": err.Error()})
		}
	}
	return value, nil
}

// Keep protocol errors intact across the experimental typed dispatch boundary.
func toRequestError(err error) *acp.RequestError {
	var requestError *acp.RequestError
	if errors.As(err, &requestError) {
		return requestError
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return acp.NewRequestCancelled(map[string]any{"error": err.Error()})
	}
	return acp.NewInternalError(map[string]any{"error": err.Error()})
}

func requireInboundKind(ctx context.Context, want acp.InboundKind, method string) *acp.RequestError {
	info, ok := acp.InboundInfoFromContext(ctx)
	if !ok {
		return acp.NewInternalError(map[string]any{"error": "ACP inbound message metadata is unavailable"})
	}
	if info.Kind != want {
		return acp.NewMethodNotFound(method)
	}
	return nil
}
