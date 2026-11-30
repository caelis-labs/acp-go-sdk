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

func (s *initialization) finish(selected ProtocolVersion, err *acp.RequestError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initializing = false
	if s.responding != nil {
		close(s.responding)
		s.responding = nil
	}
	if err == nil {
		s.selected = selected
	}
}

// beginResponse keeps admission closed during handler execution and response I/O.
func (s *initialization) beginResponse(ctx context.Context, selected ProtocolVersion) (func(*acp.RequestError), *acp.RequestError) {
	if err := s.begin(selected); err != nil {
		return nil, err
	}
	if err := acp.OnResponseWritten(ctx, func(success bool) {
		if success {
			s.finish(selected, nil)
		} else {
			s.finish(selected, acp.NewInvalidRequest(nil))
		}
	}); err != nil {
		// ProtocolRouter can also be called directly without an SDK transport.
		return func(err *acp.RequestError) { s.finish(selected, err) }, nil
	}
	return func(err *acp.RequestError) {
		if err == nil {
			s.mu.Lock()
			s.responding = make(chan struct{})
			s.mu.Unlock()
		}
	}, nil
}

func (s *initialization) admit(ctx context.Context, method string, kind acp.InboundKind, batched bool) *acp.RequestError {
	if method == AgentMethodInitialize && kind == acp.InboundRequest {
		return nil
	}
	s.mu.Lock()
	ready, responding := s.selected != 0 && !s.initializing, s.responding
	s.mu.Unlock()
	// A reader may see the next frame after the peer has read the response
	// but before the local Write returns. Wait only for an assembled response.
	// A sibling in the same batch cannot wait for its own response array.
	if responding != nil && !batched {
		select {
		case <-responding:
			s.mu.Lock()
			ready = s.selected != 0 && !s.initializing
			s.mu.Unlock()
		case <-ctx.Done():
		}
	}
	if method == AgentMethodInitialize || !ready {
		return acp.NewInvalidRequest(map[string]any{"error": "initialize must succeed before other methods"})
	}
	return nil
}

// route makes request admission atomic with ending the repeat window.
func (s *initialization) route(ctx context.Context) (ProtocolVersion, bool) {
	info, ok := acp.InboundInfoFromContext(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if (!ok || info.Kind == acp.InboundRequest) && s.selected != 0 {
		s.otherRequest = true
	}
	return s.selected, s.initializing
}

func (s *initialization) checkRepeatVersion(requested ProtocolVersion) *acp.RequestError {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selected == 2 && requested < 2 {
		return acp.NewInvalidRequest(map[string]any{"error": "a repeated initialize must use the selected protocol version"})
	}
	return nil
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

func (a *AgentSideConnection) initialize(ctx context.Context, params json.RawMessage) (result any, reqErr *acp.RequestError) {
	// Version is inspected before version-specific fields, including required info.
	requested, err := ProtocolVersionFromInitialize(params)
	if err != nil {
		return nil, acp.NewInvalidParams(map[string]any{"error": err.Error()})
	}
	if reqErr := a.checkRepeatVersion(requested); reqErr != nil {
		return nil, reqErr
	}
	selected, err := SelectProtocolVersion(requested)
	if err != nil {
		return nil, NewUnsupportedProtocolVersion(requested, []ProtocolVersion{2})
	}
	finish, reqErr := a.beginResponse(ctx, selected)
	if reqErr != nil {
		return nil, reqErr
	}
	defer func() { finish(reqErr) }()
	req, reqErr := decodeInitializeRequest(params, requested, selected)
	if reqErr != nil {
		return nil, reqErr
	}
	resp, err := a.agent.Initialize(ctx, req)
	if err != nil {
		return nil, toRequestError(err)
	}
	if resp.ProtocolVersion != selected {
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
