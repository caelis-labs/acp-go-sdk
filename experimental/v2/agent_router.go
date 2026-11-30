package v2

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	acp "github.com/caelis-labs/acp-go-sdk"
)

// NegotiatedAgentConnection contains the selected typed connection. Only
// one of V1 and V2 is populated.
type NegotiatedAgentConnection struct {
	V1 *acp.AgentSideConnection
	V2 *AgentSideConnection
}

// NegotiateAgentStdio routes the first valid initialize to the matching typed
// dispatcher. That dispatcher owns the stream until it closes. Stable-only
// connections use the original v1 constructor. To interrupt a blocked first
// read on cancellation, supply a peerOutput that implements io.Closer.
func NegotiateAgentStdio(ctx context.Context, stable acp.Agent, experimental Agent, peerInput io.Writer, peerOutput io.Reader, opts acp.ConnectionOptions) (NegotiatedAgentConnection, error) {
	if stable == nil && experimental == nil {
		return NegotiatedAgentConnection{}, errors.New("acp: agent implementation is required")
	}
	if stable == nil {
		peer, err := NewAgentSideConnectionWithOptions(experimental, peerInput, peerOutput, opts)
		return NegotiatedAgentConnection{V2: peer}, err
	}
	if experimental == nil {
		peer, err := acp.NewAgentSideConnectionWithOptions(stable, peerInput, peerOutput, opts)
		return NegotiatedAgentConnection{V1: peer}, err
	}

	var handle acp.MethodHandler
	conn, err := acp.NewUnstartedConnection(func(ctx context.Context, method string, params json.RawMessage) (any, *acp.RequestError) {
		return handle(ctx, method, params)
	}, peerInput, peerOutput, opts)
	if err != nil {
		return NegotiatedAgentConnection{}, err
	}

	var version ProtocolVersion
	if err := conn.ReadTransportPreface(ctx, func(frame acp.TransportFrame) (bool, json.RawMessage, *acp.RequestError) {
		version = 0
		var id json.RawMessage
		var reject *acp.RequestError
		picked := frame.MatchRequest(func(method string, requestID, params json.RawMessage) bool {
			if method != AgentMethodInitialize {
				id, reject = requestID, acp.NewInvalidRequest(nil)
				return false
			}
			if opts.AcceptRequestID != nil && !opts.AcceptRequestID(requestID) {
				id, reject = nil, acp.NewInvalidRequest(nil)
				return false
			}
			selected, responseID, problem := selectAgentInitialize(requestID, params)
			if frame.Kind == acp.FrameKindBatch && selected == 1 {
				version = selected
				return false // Look for a v2 initialize before accepting a v1 batch.
			}
			version, id, reject = max(version, selected), responseID, problem
			return selected != 0
		})
		picked = picked || version != 0
		if picked && frame.Kind == acp.FrameKindBatch && (version == ProtocolVersionNumber || opts.RejectBatch) {
			return false, nil, acp.NewInvalidRequest(nil)
		}
		if picked || frame.IsUnsolicited() {
			return picked, nil, nil
		}
		if reject == nil {
			reject = frame.ProtocolError()
			if reject == nil {
				reject = acp.NewInvalidRequest(nil)
			}
		}
		return false, id, reject
	}); err != nil {
		return NegotiatedAgentConnection{}, err
	}

	if version == ProtocolVersionNumber {
		peer := &AgentSideConnection{conn: conn, agent: experimental}
		handle = peer.handle
		conn.SetNegotiatedEnvelopePolicy(true, IsValidRequestID)
		conn.SetInboundAdmission(peer.admit)
		conn.Start()
		return NegotiatedAgentConnection{V2: peer}, nil
	}

	peer := acp.NewAgentSideConnectionView(conn, stable)
	var init initialization
	handle = func(ctx context.Context, method string, params json.RawMessage) (result any, reqErr *acp.RequestError) {
		// After the first published initialize the stable handler owns all
		// request behavior, including repeated initialize.
		if version, _ := init.route(ctx); method != AgentMethodInitialize || version != 0 {
			return peer.Handle(ctx, method, params)
		}
		finish, err := init.beginResponse(ctx, 1)
		if err != nil {
			return nil, err
		}
		defer func() { finish(reqErr) }()
		return peer.Handle(ctx, method, params)
	}
	conn.SetInboundAdmission(init.admit)
	conn.Start()
	return NegotiatedAgentConnection{V1: peer}, nil
}

func selectAgentInitialize(id, params json.RawMessage) (ProtocolVersion, json.RawMessage, *acp.RequestError) {
	requested, err := ProtocolVersionFromInitialize(params)
	if err != nil {
		return 0, id, acp.NewInvalidParams(map[string]any{"error": err.Error()})
	}
	switch {
	case requested == 1:
		if _, reqErr := decodeParams[acp.InitializeRequest](params); reqErr != nil {
			return 0, id, reqErr
		}
		return 1, id, nil
	case requested >= ProtocolVersionNumber:
		if !IsValidRequestID(id) {
			return 0, nil, acp.NewInvalidRequest(nil)
		}
		if _, reqErr := decodeInitializeRequest(params, requested, ProtocolVersionNumber); reqErr != nil {
			return 0, id, reqErr
		}
		return ProtocolVersionNumber, id, nil
	default:
		return 0, id, NewUnsupportedProtocolVersion(requested, []ProtocolVersion{1, ProtocolVersionNumber})
	}
}
