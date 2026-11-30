package v2

import (
	"context"
	"encoding/json"
	"fmt"

	acp "github.com/caelis-labs/acp-go-sdk"
)

// ProtocolVersionFromInitialize reads protocolVersion from initialize params.
func ProtocolVersionFromInitialize(params json.RawMessage) (ProtocolVersion, error) {
	var req struct {
		ProtocolVersion *ProtocolVersion `json:"protocolVersion"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return 0, err
	}
	if req.ProtocolVersion == nil {
		return 0, fmt.Errorf("protocolVersion is required")
	}
	return *req.ProtocolVersion, nil
}

// SelectProtocolVersion selects v2 for peers supporting v2 or a newer version.
func SelectProtocolVersion(requested ProtocolVersion) (ProtocolVersion, error) {
	if requested >= ProtocolVersionNumber {
		return ProtocolVersionNumber, nil
	}
	return 0, fmt.Errorf("unsupported protocol version %d, experimental v2 requires %d", requested, ProtocolVersionNumber)
}

// ProtocolRouter pins v1 or v2 on the first initialize request and then
// forwards later methods to that implementation. It is experimental and does
// not mix v1 and v2 types in the stable root package. When using this router
// with a raw acp.Connection, install Admit with Connection.SetInboundAdmission
// before starting the connection so initialization follows wire order. Set
// ConnectionOptions.RejectBatch and AcceptRequestID: IsValidRequestID to reject
// v2 batches and invalid request IDs.
type ProtocolRouter struct {
	V1 acp.MethodHandler
	V2 acp.MethodHandler

	initialization
}

type routedInitializeKey struct{}
type routedVersionKey struct{}

type routedInitialize struct {
	version ProtocolVersion
	handler acp.MethodHandler
	params  json.RawMessage
}

// Admit reserves initialization or closes the repeat window in reader order.
// Install it on the same connection that invokes Handle.
func (r *ProtocolRouter) Admit(ctx context.Context, method string, params json.RawMessage, kind acp.InboundKind) (context.Context, *acp.RequestError) {
	if err := r.awaitResponse(ctx); err != nil {
		return ctx, toRequestError(err)
	}
	if method != AgentMethodInitialize {
		selected, err := r.admitFollowing(kind)
		if err != nil {
			return ctx, err
		}
		return context.WithValue(ctx, routedVersionKey{}, selected), nil
	}
	if kind != acp.InboundRequest {
		return ctx, acp.NewMethodNotFound(method)
	}
	init, err := r.prepareInitialize(ctx, params)
	if err != nil {
		return ctx, err
	}
	if _, err := r.beginResponse(ctx, init.version); err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, routedInitializeKey{}, init), nil
}

// Handle implements acp.MethodHandler. Direct callers without a reader-side
// admission hook use invocation order.
func (r *ProtocolRouter) Handle(ctx context.Context, method string, params json.RawMessage) (any, *acp.RequestError) {
	info, ok := acp.InboundInfoFromContext(ctx)
	kind := acp.InboundRequest
	if ok {
		kind = info.Kind
	}
	if method != AgentMethodInitialize {
		selected, admitted := ctx.Value(routedVersionKey{}).(ProtocolVersion)
		if !admitted {
			var err *acp.RequestError
			selected, err = r.admitFollowing(kind)
			if err != nil {
				return nil, err
			}
		}
		if selected == ProtocolVersionNumber {
			if err := validateRequestID(ctx); err != nil {
				return nil, err
			}
			return r.V2(ctx, method, params)
		}
		return r.V1(ctx, method, params)
	}
	if init, ok := ctx.Value(routedInitializeKey{}).(routedInitialize); ok {
		if init.version == ProtocolVersionNumber {
			if err := validateRequestID(ctx); err != nil {
				return nil, err
			}
		}
		return init.handler(ctx, method, init.params)
	}
	if kind != acp.InboundRequest {
		return nil, acp.NewMethodNotFound(method)
	}
	if err := r.awaitResponse(ctx); err != nil {
		return nil, toRequestError(err)
	}
	init, err := r.prepareInitialize(ctx, params)
	if err != nil {
		return nil, err
	}
	finish, err := r.beginResponse(ctx, init.version)
	if err != nil {
		return nil, err
	}
	result, reqErr := init.handler(ctx, method, init.params)
	finish(reqErr)
	return result, reqErr
}

func (r *ProtocolRouter) prepareInitialize(ctx context.Context, params json.RawMessage) (routedInitialize, *acp.RequestError) {
	if err := r.checkRepeatWindow(); err != nil {
		return routedInitialize{}, err
	}
	requested, err := ProtocolVersionFromInitialize(params)
	if err != nil {
		return routedInitialize{}, acp.NewInvalidParams(map[string]any{"error": err.Error()})
	}
	if r.selectedVersion() == ProtocolVersionNumber && requested < ProtocolVersionNumber {
		return routedInitialize{}, NewUnsupportedProtocolVersion(requested, []ProtocolVersion{ProtocolVersionNumber})
	}
	var handler acp.MethodHandler
	selected := ProtocolVersion(0)
	switch {
	case r.V1 != nil && r.V2 == nil:
		handler, selected = r.V1, 1 // Legacy v1-only fallback.
	case requested >= 2 && r.V2 != nil:
		handler, selected = r.V2, 2
	case requested >= 1 && r.V1 != nil:
		handler, selected = r.V1, 1
	}
	if handler == nil {
		supported := []ProtocolVersion{}
		if r.V1 != nil {
			supported = append(supported, 1)
		}
		if r.V2 != nil {
			supported = append(supported, 2)
		}
		return routedInitialize{}, NewUnsupportedProtocolVersion(requested, supported)
	}
	if selected == 2 {
		if err := validateRequestID(ctx); err != nil {
			return routedInitialize{}, err
		}
	}
	if selected == 2 || (selected == 1 && requested >= 2) {
		params, err = normalizeInitialize(params, requested, selected)
		if err != nil {
			return routedInitialize{}, acp.NewInvalidParams(map[string]any{"error": err.Error()})
		}
	}

	if selected != requested {
		// Rewrite only the version. A typed decode/re-encode would discard
		// future fields and capability payloads needed by a downstream handler.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(params, &fields); err != nil {
			return routedInitialize{}, acp.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		if selected == 1 && requested >= ProtocolVersionNumber {
			fields, err = v1InitializeFields(params, fields)
			if err != nil {
				return routedInitialize{}, acp.NewInvalidParams(map[string]any{"error": err.Error()})
			}
		}
		fields["protocolVersion"] = json.RawMessage(fmt.Sprint(selected))
		params, err = json.Marshal(fields)
		if err != nil {
			return routedInitialize{}, acp.NewInvalidParams(map[string]any{"error": err.Error()})
		}
	}
	return routedInitialize{version: selected, handler: handler, params: params}, nil
}

// Only shared capabilities survive a fallback to the stable v1 surface.
// Unknown v2 capabilities must never enable client filesystem or terminal I/O.
func v1InitializeFields(params json.RawMessage, fields map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	var request InitializeRequest
	if err := json.Unmarshal(params, &request); err != nil {
		return nil, err
	}
	if err := request.Validate(); err != nil {
		return nil, err
	}
	capabilities := make(map[string]json.RawMessage)
	var source map[string]json.RawMessage
	if raw := fields["capabilities"]; raw != nil {
		if err := json.Unmarshal(raw, &source); err != nil {
			return nil, err
		}
	}
	for _, key := range []string{"elicitation", "_meta"} {
		if raw := source[key]; raw != nil {
			capabilities[key] = raw
		}
	}
	if request.Capabilities.Auth != nil {
		terminal, err := json.Marshal(request.Capabilities.Auth.Terminal != nil)
		if err != nil {
			return nil, err
		}
		authFields := map[string]json.RawMessage{"terminal": terminal}
		if request.Capabilities.Auth.Meta != nil {
			meta, err := json.Marshal(request.Capabilities.Auth.Meta)
			if err != nil {
				return nil, err
			}
			authFields["_meta"] = meta
		}
		auth, err := json.Marshal(authFields)
		if err != nil {
			return nil, err
		}
		capabilities["auth"] = auth
	}
	rawCapabilities, err := json.Marshal(capabilities)
	if err != nil {
		return nil, err
	}
	result := map[string]json.RawMessage{"clientInfo": fields["info"], "clientCapabilities": rawCapabilities}
	if meta := fields["_meta"]; meta != nil {
		result["_meta"] = meta
	}
	return result, nil
}
