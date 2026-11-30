package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	defaultMaxFrameSize           = 10 * 1024 * 1024
	defaultMaxPendingRequests     = 1024
	defaultMaxHandlerConcurrency  = 32
	defaultMaxQueuedRequests      = 128
	defaultMaxQueuedNotifications = 1024
	defaultMaxNotificationBytes   = 32 << 20
	defaultMaxQueuedWrites        = 1024
)

var (
	ErrConnectionClosed         = errors.New("acp: connection closed")
	ErrPeerClosed               = errors.New("acp: peer closed connection")
	ErrFrameTooLarge            = errors.New("acp: frame exceeds configured limit")
	ErrPendingRequestsExceeded  = errors.New("acp: pending request limit exceeded")
	ErrRequestQueueFull         = errors.New("acp: inbound request queue full")
	ErrNotificationQueueFull    = errors.New("acp: inbound notification queue full")
	ErrAfterResponseUnavailable = errors.New("acp: after-response callback requires an inbound request context")
	ErrAfterResponseQueueFull   = errors.New("acp: batch after-response callback limit exceeded")
	ErrAfterResponseRegistered  = errors.New("acp: after-response callback already registered")
)

// ConnectionOptions bounds every connection-owned queue and source of
// concurrency. Zero values select the documented defaults.
type ConnectionOptions struct {
	MaxFrameSize           int
	MaxPendingRequests     int
	MaxHandlerConcurrency  int
	MaxQueuedRequests      int
	MaxQueuedNotifications int
	// MaxNotificationBytes bounds queued and currently executing notification payloads.
	MaxNotificationBytes int
	MaxQueuedWrites      int
	// AcceptNotification is an optional method-only admission predicate. False
	// discards an unsupported notification before it occupies queue capacity or
	// an ordering watermark. It runs on the reader and must not block, panic, or
	// call this connection. Requests, responses and $/cancel_request bypass it.
	AcceptNotification func(method string) bool
	// RejectBatch rejects each inbound JSON array as one invalid request before
	// dispatching any entries. The default preserves JSON-RPC batch support.
	RejectBatch bool
	// AcceptRequestID is an optional profile-specific request ID validator.
	// False rejects the request with -32600 and a null response ID before
	// admission or dispatch. It runs on the reader and must not block, panic,
	// or call this connection. Responses and notifications bypass it. The
	// default accepts the stable JSON-RPC string, number and null ID forms.
	AcceptRequestID func(json.RawMessage) bool
	Logger          *slog.Logger
}

// DefaultConnectionOptions returns the production defaults used by
// NewConnection.
func DefaultConnectionOptions() ConnectionOptions {
	return ConnectionOptions{
		MaxFrameSize:           defaultMaxFrameSize,
		MaxPendingRequests:     defaultMaxPendingRequests,
		MaxHandlerConcurrency:  defaultMaxHandlerConcurrency,
		MaxQueuedRequests:      defaultMaxQueuedRequests,
		MaxQueuedNotifications: defaultMaxQueuedNotifications,
		MaxNotificationBytes:   defaultMaxNotificationBytes,
		MaxQueuedWrites:        defaultMaxQueuedWrites,
	}
}

func normalizeConnectionOptions(opts ConnectionOptions) (ConnectionOptions, error) {
	defaults := DefaultConnectionOptions()
	if opts.MaxFrameSize == 0 {
		opts.MaxFrameSize = defaults.MaxFrameSize
	}
	if opts.MaxPendingRequests == 0 {
		opts.MaxPendingRequests = defaults.MaxPendingRequests
	}
	if opts.MaxHandlerConcurrency == 0 {
		opts.MaxHandlerConcurrency = defaults.MaxHandlerConcurrency
	}
	if opts.MaxQueuedRequests == 0 {
		opts.MaxQueuedRequests = defaults.MaxQueuedRequests
	}
	if opts.MaxQueuedNotifications == 0 {
		opts.MaxQueuedNotifications = defaults.MaxQueuedNotifications
	}
	if opts.MaxNotificationBytes == 0 {
		opts.MaxNotificationBytes = defaults.MaxNotificationBytes
	}
	if opts.MaxQueuedWrites == 0 {
		opts.MaxQueuedWrites = defaults.MaxQueuedWrites
	}
	if opts.MaxFrameSize < 1 ||
		opts.MaxPendingRequests < 1 ||
		opts.MaxHandlerConcurrency < 1 ||
		opts.MaxQueuedRequests < 1 ||
		opts.MaxQueuedNotifications < 1 ||
		opts.MaxNotificationBytes < 1 ||
		opts.MaxQueuedWrites < 1 {
		return ConnectionOptions{}, errors.New("acp: connection limits must be positive")
	}
	return opts, nil
}

type anyMessage struct {
	JSONRPC  string           `json:"jsonrpc"`
	ID       *json.RawMessage `json:"id,omitempty"`
	Method   string           `json:"method,omitempty"`
	Params   json.RawMessage  `json:"params,omitempty"`
	Result   json.RawMessage  `json:"result,omitempty"`
	Error    *RequestError    `json:"error,omitempty"`
	hasError bool
}

// UnmarshalJSON preserves the distinction between an omitted id and the
// explicit JSON-RPC id value null. encoding/json otherwise decodes both into a
// nil *json.RawMessage, which would misclassify null-id requests as
// notifications.
func (m *anyMessage) UnmarshalJSON(data []byte) error {
	type wireMessage anyMessage
	var decoded wireMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if rawID, ok := fields["id"]; ok {
		id := json.RawMessage(append([]byte(nil), rawID...))
		decoded.ID = &id
	}
	_, decoded.hasError = fields["error"]
	*m = anyMessage(decoded)
	return nil
}

type responseEnvelope struct {
	msg                   anyMessage
	receiveErr            error
	notificationWatermark uint64
	delivery              *responseDelivery
}

type pendingResponse struct {
	done      chan struct{}
	once      sync.Once
	response  responseEnvelope
	err       error
	delivery  *responseDelivery
	admitted  bool                              // guarded by Connection.mu
	responded bool                              // guarded by Connection.mu
	receive   func(json.RawMessage, bool) error // installed before admission
}

func (p *pendingResponse) complete(response responseEnvelope, err error) {
	p.once.Do(func() {
		p.response = response
		p.err = err
		close(p.done)
	})
}

func (p *pendingResponse) result() (responseEnvelope, error) {
	return p.response, p.err
}

type responseDelivery struct {
	done     chan struct{}
	once     sync.Once
	previous *responseDelivery
}

type cancelRequestParams struct {
	RequestID json.RawMessage `json:"requestId"`
}

type queuedNotification struct {
	ctx      context.Context
	seq      uint64
	delivery *responseDelivery
	msg      anyMessage
}

type afterResponseContextKey struct{}

type afterResponseState struct {
	mu       sync.Mutex
	sealed   bool
	callback func(context.Context) error
	wire     responseWriteHooks
	reserve  func() error
}

func (s *afterResponseState) add(callback func(context.Context) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sealed {
		return ErrAfterResponseUnavailable
	}
	if s.callback != nil {
		return ErrAfterResponseRegistered
	}
	if s.reserve != nil {
		if err := s.reserve(); err != nil {
			return err
		}
	}
	s.callback = callback
	return nil
}

func (s *afterResponseState) seal() (func(context.Context) error, responseWriteHooks) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sealed = true
	callback := s.callback
	s.callback = nil
	return callback, s.wire
}

type notificationSequenceContextKey struct{}

type notificationFrame struct {
	mu     sync.Mutex
	seq    uint64
	active bool
}

type queuedRequest struct {
	msg    anyMessage
	idKey  string
	ctx    context.Context
	cancel context.CancelCauseFunc
	reply  responseWriter
}

type responseCompletion struct {
	wire     responseWriteHooks
	finish   func()
	callback func(context.Context) error
}

type responseWriter func(ctx context.Context, msg anyMessage, completion responseCompletion) error

type batchReply struct {
	c           *Connection
	mu          sync.Mutex
	remaining   int
	replies     []anyMessage
	present     []bool
	completions []responseCompletion
}

type responseWriteHooks struct {
	before func()
	after  func(bool)
}

type queuedWrite struct {
	ctx        context.Context
	data       []byte
	done       chan writeResult
	beginWrite func() error
	wire       responseWriteHooks
}

type writeResult struct {
	err error
}

// MethodHandler dispatches one inbound ACP request or notification.
type MethodHandler func(ctx context.Context, method string, params json.RawMessage) (any, *RequestError)

// AfterResponse registers callback to run after the successful response for
// the current inbound request has been written. At most one callback may be
// registered per request. It runs synchronously with a connection-lifetime
// context after the request context has been canceled. Batch callbacks run on
// a dedicated connection worker after the entire response array is written.
// At most MaxPendingRequests batch callbacks may be reserved at once;
// registration returns ErrAfterResponseQueueFull when that limit is reached.
func AfterResponse(ctx context.Context, callback func(context.Context) error) error {
	if callback == nil {
		return errors.New("acp: after-response callback is required")
	}
	state, ok := ctx.Value(afterResponseContextKey{}).(*afterResponseState)
	if !ok {
		return ErrAfterResponseUnavailable
	}
	return state.add(callback)
}

// OnResponseWrite registers non-blocking writer callbacks for an inbound
// request. Before runs when the complete response frame is ready to write,
// including all results of a batch. After reports whether a successful result
// was written. Use AfterResponse for callbacks that initiate work or I/O.
func OnResponseWrite(ctx context.Context, before func(), after func(bool)) error {
	state, ok := ctx.Value(afterResponseContextKey{}).(*afterResponseState)
	if !ok || before == nil || after == nil {
		return ErrAfterResponseUnavailable
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.sealed || state.wire.after != nil {
		return ErrAfterResponseUnavailable
	}
	state.wire = responseWriteHooks{before: before, after: after}
	return nil
}

type envelopePolicy struct {
	rejectBatch bool
	requestID   func(json.RawMessage) bool
}

// Connection is a bounded, bidirectional JSON-RPC 2.0 connection over
// newline-delimited JSON.
type Connection struct {
	w       io.Writer
	r       io.Reader
	handler MethodHandler
	opts    ConnectionOptions

	ctx    context.Context
	cancel context.CancelCauseFunc

	nextID       atomic.Uint64
	logger       atomic.Pointer[slog.Logger]
	envelopes    atomic.Pointer[envelopePolicy]
	preface      *transportPreface
	admitInbound func(context.Context, string, json.RawMessage, InboundKind) (context.Context, *RequestError)

	mu       sync.Mutex
	pending  map[string]*pendingResponse
	inflight map[string]context.CancelCauseFunc

	notifyMu                    sync.Mutex
	notificationBytes           int
	lastEnqueuedNotificationSeq uint64
	completedNotificationSeq    uint64
	completedNotifications      map[uint64]struct{}
	notificationProgress        chan struct{}

	deliveryMu            sync.Mutex
	lastResponseDelivery  *responseDelivery
	responseDeliverySlots chan struct{}

	requestQueue       chan queuedRequest
	notificationQueue  chan queuedNotification
	writeQueue         chan queuedWrite
	cancelQueue        chan string
	batchCallbackQueue chan func(context.Context) error
	batchCallbackSlots chan struct{}

	shutdownOnce sync.Once
	wg           sync.WaitGroup
	waitDone     chan struct{}
}

// NewConnection creates a connection with bounded production defaults.
func NewConnection(handler MethodHandler, peerInput io.Writer, peerOutput io.Reader) *Connection {
	c, err := NewConnectionWithOptions(handler, peerInput, peerOutput, ConnectionOptions{})
	if err != nil {
		panic(err)
	}
	return c
}

// NewConnectionWithOptions creates a connection with explicit resource
// limits. After successful construction, the connection owns peerInput and
// peerOutput and closes them when the connection shuts down if they implement
// io.Closer. A failed construction does not take ownership of either stream.
func NewConnectionWithOptions(handler MethodHandler, peerInput io.Writer, peerOutput io.Reader, opts ConnectionOptions) (*Connection, error) {
	c, err := constructConnection(handler, peerInput, peerOutput, opts)
	if err != nil {
		return nil, err
	}
	c.start()
	return c, nil
}

// NewUnstartedConnection constructs a bounded connection without starting I/O
// workers. Call Start after reverse-call receivers are assigned. Experimental
// versioned surfaces use this to avoid a first-frame race.
func NewUnstartedConnection(handler MethodHandler, peerInput io.Writer, peerOutput io.Reader, opts ConnectionOptions) (*Connection, error) {
	return constructConnection(handler, peerInput, peerOutput, opts)
}

// Start launches connection-owned I/O workers. It must be called exactly once
// after NewUnstartedConnection.
func (c *Connection) Start() {
	c.start()
}

// SetNegotiatedEnvelopePolicy sets additional rules for subsequent inbound
// frames. Rules configured in ConnectionOptions continue to apply.
func (c *Connection) SetNegotiatedEnvelopePolicy(rejectBatch bool, requestID func(json.RawMessage) bool) {
	c.envelopes.Store(&envelopePolicy{rejectBatch: rejectBatch, requestID: requestID})
}

// SetInboundAdmission installs a reader-side check before dispatch. On success,
// return ctx or a context derived from it for the handler. The check may await
// connection-local state and must never depend on another inbound frame.
// Request admission can register OnResponseWrite; a request rejected before
// dispatch reports an unsuccessful write to that callback. Configure before
// Start. Rejected notifications are ignored. Treat params as read-only.
func (c *Connection) SetInboundAdmission(admit func(context.Context, string, json.RawMessage, InboundKind) (context.Context, *RequestError)) {
	c.admitInbound = admit
}

func constructConnection(handler MethodHandler, peerInput io.Writer, peerOutput io.Reader, opts ConnectionOptions) (*Connection, error) {
	if peerInput == nil || peerOutput == nil {
		return nil, errors.New("acp: peer input and output are required")
	}
	normalized, err := normalizeConnectionOptions(opts)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancelCause(context.Background())
	c := &Connection{
		w:                      peerInput,
		r:                      peerOutput,
		handler:                handler,
		opts:                   normalized,
		ctx:                    ctx,
		cancel:                 cancel,
		pending:                make(map[string]*pendingResponse),
		inflight:               make(map[string]context.CancelCauseFunc),
		completedNotifications: make(map[uint64]struct{}),
		notificationProgress:   make(chan struct{}),
		responseDeliverySlots:  make(chan struct{}, normalized.MaxPendingRequests),
		requestQueue:           make(chan queuedRequest, normalized.MaxQueuedRequests),
		notificationQueue:      make(chan queuedNotification, normalized.MaxQueuedNotifications),
		writeQueue:             make(chan queuedWrite, normalized.MaxQueuedWrites),
		cancelQueue:            make(chan string, normalized.MaxPendingRequests),
		waitDone:               make(chan struct{}),
		batchCallbackQueue:     make(chan func(context.Context) error, normalized.MaxPendingRequests),
		batchCallbackSlots:     make(chan struct{}, normalized.MaxPendingRequests),
	}
	if normalized.Logger != nil {
		c.logger.Store(normalized.Logger)
	}
	return c, nil
}

func (c *Connection) start() {
	workerCount := c.opts.MaxHandlerConcurrency
	c.wg.Add(4 + workerCount)
	go c.receive()
	go c.processNotifications()
	go c.processWrites()
	go c.processCancelRequests()
	for range workerCount {
		go c.processRequests()
	}
	callbacksDone := make(chan struct{})
	go func() {
		defer close(callbacksDone)
		for callback := range c.batchCallbackQueue {
			c.runAfterResponse(callback)
			<-c.batchCallbackSlots
		}
	}()
	go func() {
		c.wg.Wait()
		close(c.batchCallbackQueue)
		<-callbacksDone
		close(c.waitDone)
	}()
}

// SetLogger installs a logger used for non-payload diagnostics.
func (c *Connection) SetLogger(logger *slog.Logger) {
	c.logger.Store(logger)
}

func (c *Connection) loggerOrDefault() *slog.Logger {
	if logger := c.logger.Load(); logger != nil {
		return logger
	}
	return slog.Default()
}

func (c *Connection) receive() {
	defer c.wg.Done()

	var scanner *bufio.Scanner
	if c.preface != nil {
		preface := c.preface
		c.preface = nil
		scanner = preface.scanner
		if !c.dispatchFrame(preface.first) {
			return
		}
	} else {
		scanner = c.newTransportScanner()
	}
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		policy := c.envelopes.Load()
		rejectBatch := c.opts.RejectBatch || (policy != nil && policy.rejectBatch)
		if !c.dispatchFrame(parseTransportFrame(line, rejectBatch)) {
			return
		}
	}
	c.shutdown(transportReadCause(scanner))
}

func (c *Connection) dispatchFrame(frame TransportFrame) bool {
	switch frame.Kind {
	case FrameKindMalformed:
		err := frame.err
		if err == nil {
			err = NewParseError(nil)
		}
		if err.Code == -32700 {
			c.loggerOrDefault().Warn("discarding malformed JSON-RPC frame")
		} else {
			c.loggerOrDefault().Warn("discarding invalid JSON-RPC frame")
		}
		c.sendProtocolError(err)
		return true
	case FrameKindSingle:
		return c.dispatchMessage(frame.single, nil, false)
	case FrameKindBatch:
		return c.dispatchBatch(frame)
	default:
		c.sendProtocolError(NewInvalidRequest(nil))
		return true
	}
}

func (c *Connection) dispatchBatch(frame TransportFrame) bool {
	replyIndexes := make([]int, len(frame.entries))
	replyCount := 0
	for i, entry := range frame.entries {
		replyIndexes[i] = -1
		if entry.needsReply() {
			replyIndexes[i] = replyCount
			replyCount++
		}
	}
	var collector *batchReply
	if replyCount > 0 {
		collector = &batchReply{
			c:           c,
			remaining:   replyCount,
			replies:     make([]anyMessage, replyCount),
			present:     make([]bool, replyCount),
			completions: make([]responseCompletion, replyCount),
		}
	}
	for i, entry := range frame.entries {
		var write responseWriter
		if slot := replyIndexes[i]; slot >= 0 && collector != nil {
			write = collector.writer(slot)
		}
		if !entry.ok {
			if write != nil {
				_ = write(c.ctx, anyMessage{ID: entry.replyID(), Error: entry.err}, responseCompletion{})
			}
			continue
		}
		if !c.dispatchMessage(entry.msg, write, true) {
			return false
		}
	}
	return true
}

func (c *Connection) dispatchMessage(msg anyMessage, write responseWriter, batched bool) bool {
	if msg.JSONRPC != "2.0" {
		c.loggerOrDefault().Warn("discarding frame with invalid jsonrpc version")
		if write != nil {
			_ = write(c.ctx, anyMessage{ID: jsonRPCIDOrNull(msg.ID), Error: NewInvalidRequest(nil)}, responseCompletion{})
		} else {
			c.sendProtocolError(NewInvalidRequest(nil))
		}
		return true
	}
	if msg.ID == nil && msg.Method == jsonRPCMethodCancelRequest {
		c.handleCancelRequest(&msg)
		return true
	}
	switch {
	case msg.ID != nil && msg.Method == "":
		c.handleResponse(&msg, batched)
	case msg.Method != "" && msg.ID != nil:
		c.enqueueRequest(msg, write)
	case msg.Method != "":
		if !c.enqueueNotification(msg) {
			c.shutdown(ErrNotificationQueueFull)
			return false
		}
	default:
		c.loggerOrDefault().Warn("discarding JSON-RPC frame without id or method")
		if write != nil {
			_ = write(c.ctx, anyMessage{ID: jsonRPCIDOrNull(msg.ID), Error: NewInvalidRequest(nil)}, responseCompletion{})
		} else {
			c.sendProtocolError(NewInvalidRequest(nil))
		}
	}
	return true
}

func (c *Connection) sendProtocolError(reqErr *RequestError) {
	nullID := json.RawMessage("null")
	_ = c.sendMessage(c.ctx, anyMessage{ID: &nullID, Error: reqErr})
}

func (c *Connection) enqueueRequest(msg anyMessage, write responseWriter) {
	policy := c.envelopes.Load()
	if (c.opts.AcceptRequestID != nil && !c.opts.AcceptRequestID(*msg.ID)) ||
		(policy != nil && policy.requestID != nil && !policy.requestID(*msg.ID)) {
		nullID := json.RawMessage("null")
		_ = c.writeResponse(c.ctx, write, anyMessage{ID: &nullID, Error: NewInvalidRequest(map[string]any{"error": "invalid request id for selected profile"})})
		return
	}

	idKey, err := canonicalJSONRPCIDKey(*msg.ID)
	if err != nil {
		_ = c.writeResponse(c.ctx, write, anyMessage{ID: msg.ID, Error: NewInvalidRequest(map[string]any{"error": "invalid request id"})})
		return
	}

	reqCtx, cancel := context.WithCancelCause(c.ctx)
	afterResponse := &afterResponseState{}
	if write != nil {
		afterResponse.reserve = c.reserveBatchCallback
	}
	ctx := context.WithValue(reqCtx, afterResponseContextKey{}, afterResponse)
	inflight := false
	reject := func(err *RequestError) {
		if inflight {
			c.removeInflight(idKey)
		}
		cancel(err)
		callback, wire := afterResponse.seal()
		if write != nil && callback != nil {
			<-c.batchCallbackSlots
		}
		if wire.after != nil {
			wire.after(false)
		}
		_ = c.writeResponse(c.ctx, write, anyMessage{ID: msg.ID, Error: err})
	}
	if c.admitInbound != nil {
		if msg.Result != nil || msg.hasError {
			reject(NewInvalidRequest(nil))
			return
		}
		var err *RequestError
		ctx, err = c.admitInbound(ctx, msg.Method, msg.Params, InboundRequest)
		if err != nil {
			reject(err)
			return
		}
	}
	c.mu.Lock()
	if _, duplicate := c.inflight[idKey]; duplicate {
		c.mu.Unlock()
		reject(NewInvalidRequest(map[string]any{"error": "duplicate request id"}))
		return
	}
	c.inflight[idKey] = cancel
	c.mu.Unlock()
	inflight = true

	req := queuedRequest{msg: msg, idKey: idKey, ctx: ctx, cancel: cancel, reply: write}
	select {
	case c.requestQueue <- req:
	case <-c.Done():
		reject(toReqErr(c.connectionCause()))
	default:
		reject(NewServerOverloaded(map[string]any{"error": ErrRequestQueueFull.Error()}))
	}
}

func (c *Connection) enqueueNotification(msg anyMessage) bool {
	if c.opts.AcceptNotification != nil && !c.opts.AcceptNotification(msg.Method) {
		return true
	}
	ctx := c.ctx
	if c.admitInbound != nil {
		var err *RequestError
		ctx, err = c.admitInbound(ctx, msg.Method, msg.Params, InboundNotification)
		if err != nil {
			return true
		}
	}
	delivery := c.responseDeliveryBarrier()
	c.notifyMu.Lock()
	bytes := len(msg.Method) + len(msg.Params)
	if bytes > c.opts.MaxNotificationBytes-c.notificationBytes {
		c.notifyMu.Unlock()
		return false
	}
	seq := c.lastEnqueuedNotificationSeq + 1
	queued := queuedNotification{ctx: ctx, seq: seq, delivery: delivery, msg: msg}
	select {
	case c.notificationQueue <- queued:
		c.notificationBytes += bytes
		c.lastEnqueuedNotificationSeq = seq
		c.notifyMu.Unlock()
		return true
	default:
		c.notifyMu.Unlock()
		return false
	}
}

func (c *Connection) processRequests() {
	defer c.wg.Done()
	for {
		select {
		case <-c.Done():
			return
		case req := <-c.requestQueue:
			var once sync.Once
			finish := func() { once.Do(func() { c.removeInflight(req.idKey); req.cancel(nil) }) }
			c.handleInbound(req.ctx, &req.msg, finish, req.reply)
			if req.reply == nil {
				finish()
			}
		}
	}
}

func (c *Connection) processNotifications() {
	defer c.wg.Done()
	for {
		select {
		case <-c.Done():
			return
		case queued := <-c.notificationQueue:
			c.processNotification(queued)
		}
	}
}

func (c *Connection) processNotification(queued queuedNotification) {
	defer func() {
		c.notifyMu.Lock()
		c.notificationBytes -= len(queued.msg.Method) + len(queued.msg.Params)
		c.notifyMu.Unlock()
	}()
	if err := c.waitResponseDelivery(c.ctx, queued.delivery); err != nil {
		c.markNotificationComplete(queued.seq)
		return
	}
	select {
	case <-c.Done():
		c.markNotificationComplete(queued.seq)
		return
	default:
	}
	frame := &notificationFrame{seq: queued.seq, active: true}
	handlerCtx, cancel := context.WithCancel(context.WithValue(queued.ctx, notificationSequenceContextKey{}, frame))
	c.handleInbound(handlerCtx, &queued.msg, nil, nil)
	frame.mu.Lock()
	frame.active = false
	frame.mu.Unlock()
	cancel()
	c.markNotificationComplete(queued.seq)
}

func (c *Connection) markNotificationComplete(seq uint64) {
	c.notifyMu.Lock()
	c.completedNotifications[seq] = struct{}{}
	for {
		next := c.completedNotificationSeq + 1
		if _, ok := c.completedNotifications[next]; !ok {
			break
		}
		delete(c.completedNotifications, next)
		c.completedNotificationSeq = next
	}
	close(c.notificationProgress)
	c.notificationProgress = make(chan struct{})
	c.notifyMu.Unlock()
}

func (c *Connection) notificationAlreadyProcessed(seq uint64) bool {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()
	if c.completedNotificationSeq >= seq {
		return true
	}
	_, ok := c.completedNotifications[seq]
	return ok
}

func (c *Connection) waitResponseDelivery(ctx context.Context, delivery *responseDelivery) error {
	for delivery != nil {
		select {
		case <-delivery.done:
			select {
			case <-c.Done():
				return c.connectionCause()
			default:
			}
			delivery = delivery.previous
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-c.Done():
			return c.connectionCause()
		}
	}
	return nil
}

func (c *Connection) responseDeliveryBarrier() *responseDelivery {
	c.deliveryMu.Lock()
	defer c.deliveryMu.Unlock()
	c.pruneResponseDeliveriesLocked()
	return c.lastResponseDelivery
}

func (c *Connection) pruneResponseDeliveriesLocked() {
	for c.lastResponseDelivery != nil {
		select {
		case <-c.lastResponseDelivery.done:
			c.lastResponseDelivery = c.lastResponseDelivery.previous
			<-c.responseDeliverySlots
		default:
			return
		}
	}
}

func (c *Connection) finishResponseDelivery(delivery *responseDelivery) {
	if delivery == nil {
		return
	}
	delivery.once.Do(func() { close(delivery.done) })
	c.deliveryMu.Lock()
	c.pruneResponseDeliveriesLocked()
	c.deliveryMu.Unlock()
}

func (c *Connection) discardResponseDelivery(delivery *responseDelivery) {
	if delivery == nil {
		return
	}
	delivery.once.Do(func() {
		close(delivery.done)
		<-c.responseDeliverySlots
	})
}

func (c *Connection) processWrites() {
	defer c.wg.Done()
	for {
		select {
		case <-c.Done():
			return
		default:
		}
		select {
		case <-c.Done():
			return
		case write := <-c.writeQueue:
			if err := write.ctx.Err(); err != nil {
				write.done <- writeResult{err: err}
				continue
			}
			if write.beginWrite != nil {
				if err := write.beginWrite(); err != nil {
					write.done <- writeResult{err: err}
					continue
				}
			}
			if write.wire.before != nil {
				write.wire.before()
			}
			err := c.writeTransportBytes(write.data)
			if err != nil {
				// A callback may release inbound admission. Cancel the
				// connection before waking it after a failed frame write.
				c.shutdown(err)
			}
			if write.wire.after != nil {
				write.wire.after(err == nil)
			}
			write.done <- writeResult{err: err}
			if err != nil {
				return
			}
		}
	}
}

func (c *Connection) processCancelRequests() {
	defer c.wg.Done()
	for {
		select {
		case <-c.Done():
			return
		case idKey := <-c.cancelQueue:
			requestID := json.RawMessage(append([]byte(nil), idKey...))
			if err := c.SendNotification(c.ctx, "$/cancel_request", cancelRequestParams{RequestID: requestID}); err != nil && c.ctx.Err() == nil {
				c.loggerOrDefault().Debug("failed to send cancellation notification", "err", err)
			}
		}
	}
}

func (c *Connection) handleResponse(msg *anyMessage, batched bool) {
	idKey, err := canonicalJSONRPCIDKey(*msg.ID)
	if err != nil {
		c.loggerOrDefault().Warn("discarding response with invalid id", "err", err)
		return
	}

	c.mu.Lock()
	pending := c.pending[idKey]
	if pending != nil && pending.admitted && !pending.responded {
		pending.responded = true
	} else {
		pending = nil
	}
	c.mu.Unlock()
	if pending == nil {
		return
	}

	if pending.delivery != nil {
		c.deliveryMu.Lock()
		c.pruneResponseDeliveriesLocked()
		pending.delivery.previous = c.lastResponseDelivery
		c.lastResponseDelivery = pending.delivery
		c.deliveryMu.Unlock()
	}
	c.notifyMu.Lock()
	notificationWatermark := c.lastEnqueuedNotificationSeq
	c.notifyMu.Unlock()
	var receiveErr error
	if pending.receive != nil && msg.Error == nil {
		if msg.hasError {
			receiveErr = NewInvalidRequest(nil)
		} else {
			receiveErr = pending.receive(msg.Result, batched)
		}
	}
	pending.complete(responseEnvelope{
		receiveErr:            receiveErr,
		msg:                   *msg,
		notificationWatermark: notificationWatermark,
		delivery:              pending.delivery,
	}, nil)
}

func (c *Connection) handleCancelRequest(msg *anyMessage) {
	var params cancelRequestParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		c.loggerOrDefault().Warn("discarding invalid cancellation notification", "err", err)
		return
	}
	idKey, err := canonicalJSONRPCIDKey(params.RequestID)
	if err != nil {
		c.loggerOrDefault().Warn("discarding cancellation with invalid request id", "err", err)
		return
	}

	c.mu.Lock()
	cancel := c.inflight[idKey]
	c.mu.Unlock()
	if cancel != nil {
		cancel(context.Canceled)
	}
}

func (c *Connection) handleInbound(ctx context.Context, req *anyMessage, responseCommitted func(), write responseWriter) {
	response := anyMessage{ID: req.ID}
	if c.handler == nil && req.ID == nil {
		return
	}
	var result any
	var reqErr *RequestError
	if c.handler == nil {
		reqErr = NewMethodNotFound(req.Method)
	} else {
		result, reqErr = c.handler(withInboundInfo(ctx, req), req.Method, req.Params)
	}
	if req.ID == nil {
		if reqErr != nil && (reqErr.Code != -32601 || !strings.HasPrefix(req.Method, "_")) {
			c.loggerOrDefault().Warn("notification handler failed", "method", req.Method, "err", reqErr)
		}
		return
	}

	afterResponse := ctx.Value(afterResponseContextKey{}).(*afterResponseState)
	callback, wire := afterResponse.seal()
	responseSucceeded := false
	if reqErr != nil {
		response.Error = reqErr
	} else {
		encoded, err := json.Marshal(result)
		if err != nil {
			response.Error = NewInternalError(map[string]any{"error": err.Error()})
		} else {
			response.Result = encoded
			responseSucceeded = true
		}
	}
	if commit := wire.after; commit != nil {
		wire.after = func(written bool) {
			if write == nil && responseCommitted != nil {
				responseCommitted()
			}
			commit(responseSucceeded && written)
		}
	}

	if write != nil {
		// Release the handler before waiting for other entries in this batch.
		// Only the collector owns the reserved callback from this point onward.
		if !responseSucceeded && callback != nil {
			<-c.batchCallbackSlots
			callback = nil
		}
		_ = write(c.ctx, response, responseCompletion{wire: wire, finish: responseCommitted, callback: callback})
		return
	}
	encoded, err := encodeMessage(response)
	if err != nil {
		if wire.after != nil {
			wire.after(false)
		}
		return
	}
	if err := c.sendEncodedWithHooks(c.ctx, encoded, wire); err != nil {
		return
	}
	if wire.after == nil && responseCommitted != nil {
		responseCommitted()
	}
	if responseSucceeded && callback != nil {
		c.runAfterResponse(callback)
	}
}

func (c *Connection) reserveBatchCallback() error {
	select {
	case <-c.Done():
		return c.connectionCause()
	default:
	}
	select {
	case c.batchCallbackSlots <- struct{}{}:
		return nil
	default:
		return ErrAfterResponseQueueFull
	}
}

func (c *Connection) runAfterResponse(callback func(context.Context) error) {
	if err := callback(c.ctx); err != nil {
		c.loggerOrDefault().Warn("after-response callback failed", "err", err)
	}
}

func (c *Connection) writeResponse(ctx context.Context, write responseWriter, msg anyMessage) error {
	if write != nil {
		return write(ctx, msg, responseCompletion{})
	}
	return c.sendMessage(ctx, msg)
}

func (c *Connection) sendMessage(ctx context.Context, msg anyMessage) error {
	encoded, err := encodeMessage(msg)
	if err != nil {
		return err
	}
	return c.sendEncoded(ctx, encoded)
}

// SendTransportFrame writes one complete JSON-RPC transport value. Relays use
// this to preserve batch boundaries instead of flattening entries.
func (c *Connection) SendTransportFrame(ctx context.Context, frame TransportFrame) error {
	encoded, err := frame.Encode()
	if err != nil {
		return err
	}
	return c.sendEncoded(ctx, encoded)
}

func (c *Connection) sendEncoded(ctx context.Context, encoded []byte) error {
	return c.sendEncodedWithHooks(ctx, encoded, responseWriteHooks{})
}

func (c *Connection) sendEncodedWithHooks(ctx context.Context, encoded []byte, wire responseWriteHooks) error {
	write := queuedWrite{ctx: ctx, data: encoded, done: make(chan writeResult, 1), wire: wire}
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-c.Done():
		return c.connectionCause()
	case c.writeQueue <- write:
	}

	select {
	case result := <-write.done:
		return result.err
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-c.Done():
		return c.connectionCause()
	}
}

func encodeMessage(msg anyMessage) ([]byte, error) {
	encoded, err := marshalMessage(msg)
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

func marshalMessage(msg anyMessage) ([]byte, error) {
	msg.JSONRPC = "2.0"
	return json.Marshal(msg)
}

func encodeBatchResponses(msgs []anyMessage) ([]byte, error) {
	parts := make([]json.RawMessage, 0, len(msgs))
	for _, msg := range msgs {
		encoded, err := marshalMessage(msg)
		if err != nil {
			return nil, err
		}
		parts = append(parts, encoded)
	}
	encoded, err := json.Marshal(parts)
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

func (b *batchReply) writer(index int) responseWriter {
	return func(_ context.Context, msg anyMessage, completion responseCompletion) error {
		return b.complete(index, msg, completion)
	}
}

func (b *batchReply) complete(index int, msg anyMessage, completion responseCompletion) error {
	b.mu.Lock()
	if index < 0 || index >= len(b.replies) || b.present[index] {
		b.mu.Unlock()
		return nil
	}
	b.completions[index] = completion
	b.replies[index] = msg
	b.present[index] = true
	b.remaining--
	flush := b.remaining == 0
	b.mu.Unlock()
	if !flush {
		return nil
	}
	encoded, err := encodeBatchResponses(b.replies)
	if err == nil {
		err = b.c.sendEncodedWithHooks(b.c.ctx, encoded, responseWriteHooks{before: b.beginWrite, after: b.commit})
	} else {
		b.commit(false)
	}
	// Retire every request before any callback runs. Other entries may have
	// finished on different workers, but their IDs stay reserved until flush.
	for _, completion := range b.completions {
		if completion.finish != nil {
			completion.finish()
		}
	}
	for _, completion := range b.completions {
		callback := completion.callback
		if callback == nil {
			continue
		}
		if err != nil {
			<-b.c.batchCallbackSlots
			continue
		}
		// Registration reserved capacity, so this cannot block the reader even
		// when an invalid or overloaded entry is the last response in the batch.
		b.c.batchCallbackQueue <- callback
	}
	return err
}

func (b *batchReply) beginWrite() {
	for _, completion := range b.completions {
		if completion.wire.before != nil {
			completion.wire.before()
		}
	}
}

func (b *batchReply) commit(written bool) {
	for _, completion := range b.completions {
		if completion.wire.after != nil {
			if completion.finish != nil {
				completion.finish()
			}
			completion.wire.after(written)
		}
	}
}

// SendRequest sends a JSON-RPC request and decodes its typed result.
func SendRequest[T any](c *Connection, ctx context.Context, method string, params any) (T, error) {
	return sendRequest[T](c, ctx, method, params, nil, nil)
}

// SendRequestWithResponseHook sends a JSON-RPC request and invokes hook after
// its successful response has been decoded and all earlier notifications have
// completed. Notifications received after the response are not dispatched
// until hook returns, and its error is returned to the caller. Ordered response
// deliveries are bounded by MaxPendingRequests. The hook must not wait for work
// that depends on a later notification from c.
func SendRequestWithResponseHook[T any](c *Connection, ctx context.Context, method string, params any, hook func(context.Context, T) error) (T, error) {
	return sendRequest(c, ctx, method, params, nil, hook)
}

// SendRequestWithReceiveHook calls receive when the reader matches the
// successful response, before parsing another frame. The callback may update
// transport state and must not block or call the connection's I/O. Its
// boolean argument indicates a batched response. The optional
// delivery hook retains the ordering of SendRequestWithResponseHook.
func SendRequestWithReceiveHook[T any](c *Connection, ctx context.Context, method string, params any, receive func(json.RawMessage, bool) error, hook func(context.Context, T) error) (T, error) {
	return sendRequest(c, ctx, method, params, receive, hook)
}

func sendRequest[T any](c *Connection, ctx context.Context, method string, params any, receive func(json.RawMessage, bool) error, hook func(context.Context, T) error) (T, error) {
	var result T
	prepared, err := prepareRequestLifecycle(c, method, params, hook != nil, hook)
	if err != nil {
		return result, legacyRequestError(err)
	}
	prepared.pending.receive = receive
	if err := prepared.Dispatch(ctx, DispatchOptions{}); err != nil {
		prepared.Abandon()
		if lifecycleContextFailure(err, ctx) {
			return result, toReqErr(context.Cause(ctx))
		}
		return result, legacyRequestError(err)
	}
	result, err = prepared.Wait(ctx)
	if err != nil {
		if lifecycleContextFailure(err, ctx) {
			c.queueCancel(prepared.idKey)
			prepared.Abandon()
			return result, toReqErr(context.Cause(ctx))
		}
		return result, legacyRequestError(err)
	}
	return result, nil
}

func legacyRequestError(err error) error {
	var decodeErr *ResponseDecodeError
	if errors.As(err, &decodeErr) {
		if decodeErr.Err != nil {
			return NewInternalError(map[string]any{"error": decodeErr.Err.Error()})
		}
		return NewInternalError(map[string]any{"error": decodeErr.Error()})
	}
	var lifecycleErr *RequestLifecycleError
	if errors.As(err, &lifecycleErr) {
		return lifecycleErr.Unwrap()
	}
	return err
}

func lifecycleContextFailure(err error, ctx context.Context) bool {
	if ctx == nil || ctx.Err() == nil {
		return false
	}
	var lifecycleErr *RequestLifecycleError
	if !errors.As(err, &lifecycleErr) || !lifecycleErr.classified {
		return false
	}
	operation := lifecycleErr.Operation()
	return (operation == "dispatch" || operation == "wait") && errors.Is(lifecycleErr.Unwrap(), context.Cause(ctx))
}

func (c *Connection) prepareRequest(method string, params any) (anyMessage, string, error) {
	if method == "" {
		return anyMessage{}, "", NewInvalidRequest(map[string]any{"error": "method is required"})
	}
	id := c.nextID.Add(1)
	idRaw, err := json.Marshal(id)
	if err != nil {
		return anyMessage{}, "", err
	}
	msg := anyMessage{ID: (*json.RawMessage)(&idRaw), Method: method}
	if params != nil {
		encoded, err := json.Marshal(params)
		if err != nil {
			return anyMessage{}, "", NewInvalidParams(map[string]any{"error": err.Error()})
		}
		msg.Params = encoded
	}
	return msg, string(idRaw), nil
}

func (c *Connection) addPending(idKey string, gated bool) (*pendingResponse, error) {
	if gated {
		c.deliveryMu.Lock()
		c.pruneResponseDeliveriesLocked()
		c.deliveryMu.Unlock()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx != nil && c.ctx.Err() != nil {
		return nil, c.connectionCause()
	}
	if len(c.pending) >= c.opts.MaxPendingRequests {
		return nil, ErrPendingRequestsExceeded
	}
	pending := &pendingResponse{done: make(chan struct{})}
	if gated {
		select {
		case c.responseDeliverySlots <- struct{}{}:
			pending.delivery = &responseDelivery{done: make(chan struct{})}
		default:
			return nil, ErrPendingRequestsExceeded
		}
	}
	c.pending[idKey] = pending
	return pending, nil
}

func (c *Connection) waitNotificationsUpTo(ctx context.Context, target uint64) error {
	// A notification handler may issue a request back to the peer. If the peer
	// sends more notifications before responding, process those notifications
	// in the current ordered call stack. This avoids waiting for the current
	// notification to complete itself while retaining the response barrier for
	// progress sent before the response.
	if frame, ok := ctx.Value(notificationSequenceContextKey{}).(*notificationFrame); ok && target >= frame.seq {
		if handled, err := c.waitNotificationsReentrant(ctx, target, frame); handled {
			return err
		}
	}
	for {
		c.notifyMu.Lock()
		complete := c.completedNotificationSeq >= target
		progress := c.notificationProgress
		c.notifyMu.Unlock()
		if complete {
			return nil
		}
		select {
		case <-ctx.Done():
			return toReqErr(context.Cause(ctx))
		case <-c.Done():
			return c.connectionCause()
		case <-progress:
		}
	}
}

func (c *Connection) waitNotificationsReentrant(ctx context.Context, target uint64, frame *notificationFrame) (bool, error) {
	frame.mu.Lock()
	defer frame.mu.Unlock()
	if !frame.active {
		return false, nil
	}
	for next := frame.seq + 1; next <= target; next++ {
		if c.notificationAlreadyProcessed(next) {
			continue
		}
		select {
		case <-ctx.Done():
			return true, toReqErr(context.Cause(ctx))
		case <-c.Done():
			return true, c.connectionCause()
		case queued := <-c.notificationQueue:
			if queued.seq != next {
				c.shutdown(errors.New("acp: notification sequence invariant violated"))
				return true, c.connectionCause()
			}
			c.processNotification(queued)
		}
	}
	return true, nil
}

func (c *Connection) queueCancel(idKey string) {
	select {
	case <-c.Done():
	case c.cancelQueue <- idKey:
	default:
		c.loggerOrDefault().Debug("dropping cancellation because queue is full")
	}
}

func (c *Connection) abandonPending(idKey string, pending *pendingResponse, cause error) bool {
	c.mu.Lock()
	if c.pending[idKey] != pending || pending.responded {
		c.mu.Unlock()
		return false
	}
	delete(c.pending, idKey)
	c.mu.Unlock()
	c.discardResponseDelivery(pending.delivery)
	pending.complete(responseEnvelope{}, cause)
	return true
}

func (c *Connection) detachPending(idKey string, pending *pendingResponse) {
	c.mu.Lock()
	if c.pending[idKey] == pending {
		delete(c.pending, idKey)
	}
	c.mu.Unlock()
}

func (c *Connection) pendingResponded(idKey string, pending *pendingResponse) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending[idKey] == pending && pending.responded
}

func (c *Connection) admitPending(idKey string, pending *pendingResponse) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		return c.connectionCause()
	}
	if c.pending[idKey] != pending {
		return ErrPreparedRequestUnavailable
	}
	pending.admitted = true
	return nil
}

func (c *Connection) finishPending(idKey string, pending *pendingResponse) {
	c.mu.Lock()
	responded := pending.responded
	if c.pending[idKey] == pending {
		delete(c.pending, idKey)
	}
	c.mu.Unlock()
	if responded {
		<-pending.done
		c.finishResponseDelivery(pending.delivery)
		return
	}
	c.discardResponseDelivery(pending.delivery)
}

func (c *Connection) removeInflight(idKey string) {
	c.mu.Lock()
	delete(c.inflight, idKey)
	c.mu.Unlock()
}

// SendRequestNoResult sends a request whose successful response has no result.
func (c *Connection) SendRequestNoResult(ctx context.Context, method string, params any) error {
	_, err := SendRequest[json.RawMessage](c, ctx, method, params)
	return err
}

// SendNotification sends a JSON-RPC notification.
func (c *Connection) SendNotification(ctx context.Context, method string, params any) error {
	if method == "" {
		return NewInvalidRequest(map[string]any{"error": "method is required"})
	}
	msg := anyMessage{Method: method}
	if params != nil {
		encoded, err := json.Marshal(params)
		if err != nil {
			return NewInvalidParams(map[string]any{"error": err.Error()})
		}
		msg.Params = encoded
	}
	return c.sendMessage(ctx, msg)
}

func (c *Connection) shutdown(cause error) {
	if cause == nil {
		cause = ErrConnectionClosed
	}
	c.shutdownOnce.Do(func() {
		c.mu.Lock()
		c.cancel(cause)
		pending := make([]*pendingResponse, 0, len(c.pending))
		for idKey, response := range c.pending {
			delete(c.pending, idKey)
			pending = append(pending, response)
		}
		c.mu.Unlock()
		for _, response := range pending {
			if response.responded {
				<-response.done
				c.finishResponseDelivery(response.delivery)
				continue
			}
			response.complete(responseEnvelope{}, cause)
			c.discardResponseDelivery(response.delivery)
		}
		if closer, ok := c.r.(io.Closer); ok {
			_ = closer.Close()
		}
		if closer, ok := c.w.(io.Closer); ok {
			_ = closer.Close()
		}
	})
}

func (c *Connection) connectionCause() error {
	if cause := context.Cause(c.ctx); cause != nil {
		return cause
	}
	return ErrConnectionClosed
}

// Close idempotently terminates the connection and closes owned streams.
func (c *Connection) Close() error {
	c.shutdown(ErrConnectionClosed)
	return nil
}

// Wait blocks until all connection-owned goroutines terminate.
func (c *Connection) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-c.waitDone:
		return c.connectionCause()
	}
}

// Done is closed when the connection begins shutting down.
func (c *Connection) Done() <-chan struct{} {
	return c.ctx.Done()
}

// Err reports the immutable connection shutdown cause, or nil while active.
func (c *Connection) Err() error {
	return context.Cause(c.ctx)
}
