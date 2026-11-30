package v2

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"

	acp "github.com/caelis-labs/acp-go-sdk"
)

// initialization serializes handshake attempts and pins repeats to the selected
// profile. Notifications do not end the window for a repeated initialize.
type initialization struct {
	mu           sync.Mutex
	selected     ProtocolVersion
	initializing bool
	otherRequest bool
	responding   chan struct{}
}

func (s *initialization) begin(selected ProtocolVersion) *acp.RequestError {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initializing || (s.selected != 0 && (s.selected != 2 || selected != s.selected || s.otherRequest)) {
		return acp.NewInvalidRequest(map[string]any{"error": "initialize is not allowed in the current connection state"})
	}
	s.initializing = true
	return nil
}

func (s *initialization) finish(selected ProtocolVersion, success bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initializing = false
	if success {
		s.selected = selected
	}
	if s.responding != nil {
		close(s.responding)
		s.responding = nil
	}
}

// beginResponse reserves the handshake until the complete response succeeds.
func (s *initialization) beginResponse(ctx context.Context, selected ProtocolVersion) (func(*acp.RequestError), *acp.RequestError) {
	if err := s.begin(selected); err != nil {
		return nil, err
	}
	before := func() {
		s.mu.Lock()
		s.responding = make(chan struct{})
		s.mu.Unlock()
	}
	if err := acp.OnResponseWrite(ctx, before, func(success bool) { s.finish(selected, success) }); err != nil {
		// ProtocolRouter may be called directly without an SDK transport.
		return func(err *acp.RequestError) { s.finish(selected, err == nil) }, nil
	}
	return func(*acp.RequestError) {}, nil
}

func (s *initialization) awaitResponse(ctx context.Context) error {
	s.mu.Lock()
	responding := s.responding
	s.mu.Unlock()
	// A peer can read the complete response before the local Write returns.
	// This barrier starts only once the whole frame is ready, so requests
	// from within the same v1 initialization batch cannot wait on one another.
	if responding != nil {
		select {
		case <-responding:
		case <-ctx.Done():
		}
	}
	// The barrier and cancellation may both be ready after a failed write.
	return context.Cause(ctx)
}

// checkRepeatWindow checks phase before inspecting initialize parameters.
func (s *initialization) checkRepeatWindow() *acp.RequestError {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selected == ProtocolVersionNumber && s.otherRequest {
		return acp.NewInvalidRequest(map[string]any{"error": "initialize cannot be repeated after another request"})
	}
	return nil
}

// admitFollowing closes the repeat window in arrival order. Requests refused
// during an in-flight handshake and all notifications leave the window open.
func (s *initialization) admitFollowing(kind acp.InboundKind) (ProtocolVersion, *acp.RequestError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selected == 0 || s.initializing {
		return 0, acp.NewInvalidRequest(map[string]any{"error": "initialize must succeed before other methods"})
	}
	if kind == acp.InboundRequest {
		s.otherRequest = true
	}
	return s.selected, nil
}

func (s *initialization) selectedVersion() ProtocolVersion {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selected
}

func (s *initialization) admitStable(ctx context.Context, method string, _ json.RawMessage, kind acp.InboundKind) (context.Context, *acp.RequestError) {
	if err := s.awaitResponse(ctx); err != nil {
		return ctx, toRequestError(err)
	}
	if method == AgentMethodInitialize {
		if kind == acp.InboundRequest {
			return ctx, nil
		}
		return ctx, acp.NewMethodNotFound(method)
	}
	_, err := s.admitFollowing(kind)
	return ctx, err
}

// NewUnsupportedProtocolVersion reports the v2 negotiation error without
// adding experimental error semantics to the stable root package.
func NewUnsupportedProtocolVersion(requested ProtocolVersion, supported []ProtocolVersion) *acp.RequestError {
	if supported == nil {
		supported = []ProtocolVersion{}
	}
	return &acp.RequestError{Code: -32022, Message: "Unsupported protocol version", Data: map[string]any{"requested": requested, "supported": supported}}
}

// IsValidRequestID reports whether raw is a non-null v2 string or signed
// integer request ID. Raw ProtocolRouter connections should install it as
// ConnectionOptions.AcceptRequestID so invalid IDs produce null error IDs.
func IsValidRequestID(raw json.RawMessage) bool {
	var id RequestId
	return json.Unmarshal(raw, &id) == nil
}

func validateRequestID(ctx context.Context) *acp.RequestError {
	info, ok := acp.InboundInfoFromContext(ctx)
	if !ok || info.Kind != acp.InboundRequest {
		return nil
	}
	if !IsValidRequestID(info.RequestID) {
		return acp.NewInvalidRequest(map[string]any{"error": "ACP v2 requires a string or integer request ID"})
	}
	return nil
}

// A request written for a newer major may contain fields that this profile
// cannot parse. Preserve raw valid fields and unknown extensions; discard only
// known fields that cannot be decoded using the selected profile.
func normalizeInitialize(params json.RawMessage, requested, selected ProtocolVersion) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(params, &fields); err != nil {
		return nil, err
	}
	fields["protocolVersion"] = json.RawMessage("2")
	if requested > selected {
		var info Implementation
		if raw := fields["info"]; len(raw) == 0 || json.Unmarshal(raw, &info) != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			fields["info"] = json.RawMessage(`{"name":"unknown","version":"unknown"}`)
		}
		var caps ClientCapabilities
		if raw := fields["capabilities"]; len(raw) > 0 && json.Unmarshal(raw, &caps) != nil {
			delete(fields, "capabilities")
		}
		var meta map[string]json.RawMessage
		if raw := fields["_meta"]; len(raw) > 0 && json.Unmarshal(raw, &meta) != nil {
			delete(fields, "_meta")
		}
	}
	return json.Marshal(fields)
}

type initializeRequestKey struct{}

func (a *AgentSideConnection) admit(ctx context.Context, method string, params json.RawMessage, kind acp.InboundKind) (context.Context, *acp.RequestError) {
	if err := a.awaitResponse(ctx); err != nil {
		return ctx, toRequestError(err)
	}
	if method != AgentMethodInitialize {
		_, err := a.admitFollowing(kind)
		return ctx, err
	}
	if kind != acp.InboundRequest {
		return ctx, acp.NewMethodNotFound(method)
	}
	if err := a.checkRepeatWindow(); err != nil {
		return ctx, err
	}
	// Report an unsupported offer before decoding profile-specific fields.
	requested, err := ProtocolVersionFromInitialize(params)
	if err != nil {
		return ctx, acp.NewInvalidParams(map[string]any{"error": err.Error()})
	}
	selected, err := SelectProtocolVersion(requested)
	if err != nil {
		return ctx, NewUnsupportedProtocolVersion(requested, []ProtocolVersion{2})
	}
	req, reqErr := decodeInitializeRequest(params, requested, selected)
	if reqErr != nil {
		return ctx, reqErr
	}
	if _, reqErr = a.beginResponse(ctx, selected); reqErr != nil {
		return ctx, reqErr
	}
	return context.WithValue(ctx, initializeRequestKey{}, req), nil
}

func (a *AgentSideConnection) initialize(ctx context.Context) (any, *acp.RequestError) {
	req := ctx.Value(initializeRequestKey{}).(InitializeRequest)
	resp, err := a.agent.Initialize(ctx, req)
	if err != nil {
		return nil, toRequestError(err)
	}
	if resp.ProtocolVersion != req.ProtocolVersion {
		return nil, acp.NewInvalidParams(map[string]any{"error": "agent returned a different protocol version"})
	}
	return resp, nil
}

// decodeInitializeRequest is shared by routing and typed initialize dispatch.
func decodeInitializeRequest(params json.RawMessage, requested, selected ProtocolVersion) (InitializeRequest, *acp.RequestError) {
	normalized, err := normalizeInitialize(params, requested, selected)
	if err != nil {
		return InitializeRequest{}, acp.NewInvalidParams(map[string]any{"error": err.Error()})
	}
	return decodeParams[InitializeRequest](normalized)
}
