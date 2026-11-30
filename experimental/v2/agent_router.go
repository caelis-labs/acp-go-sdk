package v2

import (
	"bufio"
	"bytes"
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

// NegotiateAgentStdio routes the first initialize to the matching typed
// dispatcher on this NDJSON stream. With a stable implementation available,
// a newer offer selects v2 when configured and otherwise selects v1. The
// selected connection owns the original streams. No later request can switch
// the dispatchers. To interrupt a blocked first read on cancellation, supply
// a peerOutput that implements io.Closer.
func NegotiateAgentStdio(ctx context.Context, stable acp.Agent, experimental Agent, peerInput io.Writer, peerOutput io.Reader, opts acp.ConnectionOptions) (NegotiatedAgentConnection, error) {
	if stable == nil && experimental == nil {
		return NegotiatedAgentConnection{}, errors.New("acp: agent implementation is required")
	}
	if peerInput == nil || peerOutput == nil {
		return NegotiatedAgentConnection{}, errors.New("acp: agent streams are required")
	}
	if opts.MaxFrameSize < 0 {
		return NegotiatedAgentConnection{}, errors.New("acp: frame size must be positive")
	}
	if stable == nil {
		peer, err := NewAgentSideConnectionWithOptions(experimental, peerInput, peerOutput, opts)
		return NegotiatedAgentConnection{V2: peer}, err
	}
	if experimental == nil {
		peer, err := acp.NewAgentSideConnectionWithOptions(stable, peerInput, peerOutput, opts)
		return NegotiatedAgentConnection{V1: peer}, err
	}
	if opts.MaxFrameSize == 0 {
		opts.MaxFrameSize = acp.DefaultConnectionOptions().MaxFrameSize
	}
	input, useV2, err := selectAgentInput(ctx, peerOutput, opts.MaxFrameSize)
	if err != nil {
		return NegotiatedAgentConnection{}, err
	}
	if useV2 {
		peer, err := NewAgentSideConnectionWithOptions(experimental, peerInput, input, opts)
		return NegotiatedAgentConnection{V2: peer}, err
	}
	peer, err := acp.NewAgentSideConnectionWithOptions(stable, peerInput, input, opts)
	return NegotiatedAgentConnection{V1: peer}, err
}

// selectAgentInput reads the first nonblank frame and returns it to the chosen SDK
// connection verbatim. The SDK owns validation, dispatch and all later reads.
func selectAgentInput(ctx context.Context, input io.Reader, maxFrameSize int) (io.Reader, bool, error) {
	reader := bufio.NewReader(input)
	closer, _ := input.(io.Closer)
	if closer != nil {
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stop()
	}
	for {
		var frame []byte
		var err error
		for {
			var part []byte
			part, err = reader.ReadSlice('\n')
			if len(frame)+len(part) >= maxFrameSize {
				return nil, false, acp.ErrFrameTooLarge
			}
			frame = append(frame, part...)
			if !errors.Is(err, bufio.ErrBufferFull) {
				break
			}
		}
		if ctx.Err() != nil {
			return nil, false, context.Cause(ctx)
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, false, err
		}
		if len(bytes.TrimSpace(frame)) == 0 && err == nil {
			continue
		}
		next := io.MultiReader(bytes.NewReader(frame), reader)
		if closer != nil {
			next = replayInput{Reader: next, Closer: closer}
		}
		return next, requestsV2(frame), nil
	}
}

type replayInput struct {
	io.Reader
	io.Closer
}

func requestsV2(frame []byte) bool {
	type envelope struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	selectV2 := func(msg envelope) bool {
		if msg.Method != AgentMethodInitialize {
			return false
		}
		version, err := ProtocolVersionFromInitialize(msg.Params)
		if err != nil {
			return false
		}
		_, err = SelectProtocolVersion(version)
		return err == nil
	}
	var msg envelope
	if json.Unmarshal(frame, &msg) == nil {
		return selectV2(msg)
	}
	// V1 connections can initialize in a batch. If the offered version is
	// v2, route the intact batch to the SDK's v2 envelope validator.
	var batch []json.RawMessage
	if json.Unmarshal(frame, &batch) != nil {
		return false
	}
	for _, entry := range batch {
		var msg envelope
		if json.Unmarshal(entry, &msg) == nil && selectV2(msg) {
			return true
		}
	}
	return false
}
