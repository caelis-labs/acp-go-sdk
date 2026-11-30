package v2

import (
	"context"
	"encoding/json"
	"fmt"

	acp "github.com/caelis-labs/acp-go-sdk"
)

// NegotiatedInitializeResponse carries the result for the selected protocol.
// V1 retains the original stable response for backward-compatible adapters.
type NegotiatedInitializeResponse struct {
	V1 json.RawMessage
	V2 *InitializeResponse
}

// ProtocolVersion reports the profile selected by a successful initialize.
func (c *ClientSideConnection) ProtocolVersion() ProtocolVersion {
	return ProtocolVersion(c.version.Load())
}

// Negotiate offers v2 and accepts a stable v1 selection. The SDK commits the
// profile on receipt, before the next inbound frame. The optional delivery
// hook can map the selected response before later notifications are delivered.
func (c *ClientSideConnection) Negotiate(ctx context.Context, params InitializeRequest, ready func(NegotiatedInitializeResponse) error) (NegotiatedInitializeResponse, error) {
	return c.negotiate(ctx, params, true, ready)
}

func (c *ClientSideConnection) negotiate(ctx context.Context, params InitializeRequest, allowStable bool, ready func(NegotiatedInitializeResponse) error) (NegotiatedInitializeResponse, error) {
	var response NegotiatedInitializeResponse
	receive := func(raw json.RawMessage, batched bool) error {
		version, err := ProtocolVersionFromInitialize(raw)
		if err != nil {
			return err
		}
		if version > params.ProtocolVersion {
			return fmt.Errorf("acp: initialize selected protocol version %d above offer %d", version, params.ProtocolVersion)
		}
		if previous := c.ProtocolVersion(); previous != 0 && previous != version {
			return fmt.Errorf("acp: initialize changed the negotiated version from %d to %d", previous, version)
		}
		switch {
		case version == ProtocolVersionNumber:
			if batched {
				return fmt.Errorf("acp: v2 initialize result arrived in a batch")
			}
			var result InitializeResponse
			if err := json.Unmarshal(raw, &result); err != nil {
				return err
			}
			if err := result.Validate(); err != nil {
				return err
			}
			response.V2 = &result
			c.conn.SetNegotiatedEnvelopePolicy(true, IsValidRequestID)
		case version == 1 && allowStable:
			var result acp.InitializeResponse
			if err := json.Unmarshal(raw, &result); err != nil {
				return err
			}
			response.V1 = raw
		default:
			return fmt.Errorf("acp: unsupported negotiated protocol version %d", version)
		}
		c.version.Store(uint32(version))
		return nil
	}
	// The reader publishes the decoded result before completing the pending
	// request. The ordered callback runs after that synchronization.
	deliver := func(_ context.Context, _ json.RawMessage) error {
		if ready == nil {
			return nil
		}
		return ready(response)
	}
	_, err := acp.SendRequestWithReceiveHook(c.conn, ctx, AgentMethodInitialize, params, receive, deliver)
	if err != nil {
		return NegotiatedInitializeResponse{}, err
	}
	return response, nil
}
