package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// MatchRequest examines the parsed requests in a frame in wire order. Its
// predicate is called only for valid request envelopes with a v1 JSON-RPC ID.
// The predicate must treat the raw fields as read-only.
func (f TransportFrame) MatchRequest(match func(method string, id, params json.RawMessage) bool) bool {
	check := func(m anyMessage) bool {
		if m.JSONRPC != "2.0" || m.Method == "" || m.ID == nil || m.Result != nil || m.hasError {
			return false
		}
		_, err := canonicalJSONRPCIDKey(*m.ID)
		return err == nil && match(m.Method, *m.ID, m.Params)
	}
	switch f.Kind {
	case FrameKindSingle:
		return check(f.single)
	case FrameKindBatch:
		for _, entry := range f.entries {
			if entry.ok && check(entry.msg) {
				return true
			}
		}
	}
	return false
}

// IsUnsolicited reports a single notification or response that can be ignored
// by a peer which has not sent any requests.
func (f TransportFrame) IsUnsolicited() bool {
	if f.Kind != FrameKindSingle || f.single.JSONRPC != "2.0" {
		return false
	}
	m := f.single
	return (m.ID == nil && m.Method != "" && m.Result == nil && !m.hasError) ||
		(m.Method == "" && (m.Result != nil || m.hasError))
}

type transportPreface struct {
	scanner *bufio.Scanner
	first   TransportFrame
}

// ReadTransportPreface selects a first frame for an unstarted connection.
// The callback may accept the frame, ignore it, or reject it with an error
// and optional response ID. Start dispatches the accepted frame using the same
// scanner. Call this at most once before Start; it performs exclusive I/O.
// Cancellation interrupts a blocked read or write on closable streams.
func (c *Connection) ReadTransportPreface(ctx context.Context, selectFrame func(TransportFrame) (accept bool, id json.RawMessage, reject *RequestError)) error {
	stop := context.AfterFunc(ctx, func() {
		if closer, ok := c.r.(io.Closer); ok {
			_ = closer.Close()
		}
		if closer, ok := c.w.(io.Closer); ok {
			_ = closer.Close()
		}
	})
	defer stop()
	scanner := c.newTransportScanner()
	for scanner.Scan() {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		frame := parseTransportFrame(line, c.opts.RejectBatch)
		accept, id, reject := selectFrame(frame)
		if accept {
			c.preface = &transportPreface{scanner: scanner, first: frame}
			return nil
		}
		if reject != nil {
			if id == nil {
				id = json.RawMessage("null")
			}
			encoded, err := encodeMessage(anyMessage{ID: &id, Error: reject})
			if err != nil {
				return err
			}
			if err := c.writeTransportBytes(encoded); err != nil {
				if ctx.Err() != nil {
					return context.Cause(ctx)
				}
				return err
			}
		}
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return transportReadCause(scanner)
}

func (c *Connection) newTransportScanner() *bufio.Scanner {
	scanner := bufio.NewScanner(c.r)
	scanner.Buffer(make([]byte, 0, min(64*1024, c.opts.MaxFrameSize)), c.opts.MaxFrameSize)
	return scanner
}

func transportReadCause(scanner *bufio.Scanner) error {
	err := scanner.Err()
	if err == nil {
		err = io.EOF
	}
	if strings.Contains(err.Error(), "token too long") {
		return fmt.Errorf("%w: %v", ErrFrameTooLarge, err)
	}
	return transportError(TransportOperationRead, fmt.Errorf("%w: %w", ErrPeerClosed, err))
}

func (c *Connection) writeTransportBytes(data []byte) error {
	n, err := c.w.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return transportError(TransportOperationWrite, err)
	}
	return nil
}
