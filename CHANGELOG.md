# Changelog

All notable changes to this project are documented in this file.

## [1.13.1](https://github.com/caelis-labs/acp-go-sdk/compare/v1.13.0...v1.13.1) (2026-12-23)


### Bug Fixes

* **stdio:** wait for exiting Darwin process group members after leader reap ([#77](https://github.com/caelis-labs/acp-go-sdk/issues/77)) ([327447c](https://github.com/caelis-labs/acp-go-sdk/commit/327447ca211e645fad78731300203464c202e41e))

## [1.13.0](https://github.com/caelis-labs/acp-go-sdk/compare/v1.12.1...v1.13.0) (2026-12-17)


### Features

* support session options in ACP v1.39.0 and isolated v2 beta.8 ([#73](https://github.com/caelis-labs/acp-go-sdk/issues/73)) ([d159b2d](https://github.com/caelis-labs/acp-go-sdk/commit/d159b2d3dd9c0efb938d0534f3456875942b08cb))

## [1.12.1](https://github.com/caelis-labs/acp-go-sdk/compare/v1.12.0...v1.12.1) (2026-12-12)


### Bug Fixes

* sync ACP schema and official SDK pins ([#70](https://github.com/caelis-labs/acp-go-sdk/issues/70)) ([fc07023](https://github.com/caelis-labs/acp-go-sdk/commit/fc070232752dc8bae3c50def829f558b03b20e71))

## [1.12.0](https://github.com/caelis-labs/acp-go-sdk/compare/v1.11.0...v1.12.0) (2026-12-11)


### Features

* align ACP schemas and official SDKs with session titles ([#67](https://github.com/caelis-labs/acp-go-sdk/issues/67)) ([b3c4fac](https://github.com/caelis-labs/acp-go-sdk/commit/b3c4fac1b6d5bce3164bc0bff1cc5a43567b17b0))

## [1.11.0](https://github.com/caelis-labs/acp-go-sdk/compare/v1.10.0...v1.11.0) (2026-12-09)


### Features

* align ACP schemas and official SDKs ([#64](https://github.com/caelis-labs/acp-go-sdk/issues/64)) ([fbc2eab](https://github.com/caelis-labs/acp-go-sdk/commit/fbc2eabfdbbadd83964f6185b5bc1022363cec44))

## [1.10.0](https://github.com/caelis-labs/acp-go-sdk/compare/v1.9.1...v1.10.0) (2026-11-30)


### Features

* **v2:** compose typed ACP connections with standard negotiation ([0a93bb7](https://github.com/caelis-labs/acp-go-sdk/commit/0a93bb7d10dda7ca02bd37716f88bc4d29175008))

## [1.9.1](https://github.com/caelis-labs/acp-go-sdk/compare/v1.9.0...v1.9.1) (2026-11-25)


### Bug Fixes

* **protocol:** align ACP schemas and official SDK peers ([#52](https://github.com/caelis-labs/acp-go-sdk/issues/52)) ([5e09be1](https://github.com/caelis-labs/acp-go-sdk/commit/5e09be1b7c5a8ba0a9a7257ab9a115438a9a50a6))

## [1.9.0](https://github.com/caelis-labs/acp-go-sdk/compare/v1.8.0...v1.9.0) (2026-11-22)


### Features

* **protocol:** align ACP schemas and official SDK peers ([#49](https://github.com/caelis-labs/acp-go-sdk/issues/49)) ([39b3a46](https://github.com/caelis-labs/acp-go-sdk/commit/39b3a4648b1230633db30eb2c645c5abb337790b))

## [1.8.0](https://github.com/caelis-labs/acp-go-sdk/compare/v1.7.0...v1.8.0) (2026-11-19)


### Features

* **protocol:** align ACP schemas and official SDK peers ([#46](https://github.com/caelis-labs/acp-go-sdk/issues/46)) ([4104c8d](https://github.com/caelis-labs/acp-go-sdk/commit/4104c8ddd3bbcaf2f03c8a3ba44e6d503e914e4c))

## [1.7.0](https://github.com/caelis-labs/acp-go-sdk/compare/v1.6.0...v1.7.0) (2026-11-13)


### Features

* align upstream schemas and SDKs with stable system prompts ([#42](https://github.com/caelis-labs/acp-go-sdk/issues/42)) ([a571204](https://github.com/caelis-labs/acp-go-sdk/commit/a57120490868bddb77d57595b8cf5cd0fd4a90ae))


### Bug Fixes

* **protocol:** preserve v2 envelopes and gate versioned SDK interoperability ([#44](https://github.com/caelis-labs/acp-go-sdk/issues/44)) ([f614d9a](https://github.com/caelis-labs/acp-go-sdk/commit/f614d9ab91a6298f6353232f741c5e334c274537))

## [1.6.0](https://github.com/caelis-labs/acp-go-sdk/compare/v1.5.2...v1.6.0) (2026-11-04)


### Features

* **protocol:** align schema 1.29.1 and official SDK peers ([#39](https://github.com/caelis-labs/acp-go-sdk/issues/39)) ([f51363f](https://github.com/caelis-labs/acp-go-sdk/commit/f51363f2f62bb105a3c86b6f90e78621c47b025a))

## [1.5.2](https://github.com/caelis-labs/acp-go-sdk/compare/v1.5.1...v1.5.2) (2026-10-29)


### Bug Fixes

* **protocol:** align schema 1.27.0 and official SDK peers ([#37](https://github.com/caelis-labs/acp-go-sdk/issues/37)) ([2ce1ede](https://github.com/caelis-labs/acp-go-sdk/commit/2ce1edea83b28b77cdf69e57bd34fcff0fe21415))


### Protocol and compatibility

- Stable ACP remains wire major 1. The public stable API is unchanged apart
  from schema provenance constants; the schema pin is `schema-v1.27.0`.
- Experimental v2 now tracks `schema-v2.0.0-alpha.10`. Its API may change
  incompatibly: construct available commands through the `Command` union
  branch (`type: "command"`), use `ClientAuthCapabilities`, and migrate terminal
  exit codes to signed int64 and resource sizes to uint64. Request IDs cannot
  be null. Elicitation requires exactly one session/request scope.
- V2 initialization selects the highest supported version at or below the
  requested version, returns `-32022` when no version is supported, and allows
  repeated initialization before another request. Replacement lists, nullable
  patches, metadata and terminal sizes follow the pinned schema semantics.
- Official SDK peers are TypeScript 2.1.0 and Rust 3.6.0. All four stable-v1
  stdio directions cover core, session cancellation and request cancellation.
  Experimental v2 has Go wire/loopback coverage, not official-SDK v2 interop.

See the [alignment and migration notes](https://github.com/caelis-labs/acp-go-sdk/blob/v1.5.2/docs/schema-sdk-alignment-2026-10-29.md)
for the full compatibility changes and validation boundaries.

## [1.5.1](https://github.com/caelis-labs/acp-go-sdk/compare/v1.5.0...v1.5.1) (2026-10-16)


### Bug Fixes

* **protocol:** align schema 1.26.0 and official SDK peers ([#26](https://github.com/caelis-labs/acp-go-sdk/issues/26)) ([a19e71f](https://github.com/caelis-labs/acp-go-sdk/commit/a19e71feb72ac98c47c83a4704999c034fe9864a)), closes [#25](https://github.com/caelis-labs/acp-go-sdk/issues/25)

### Protocol and compatibility

- Stable ACP remains wire major 1 with unchanged public interfaces. The pinned
  `schema-v1.26.0` stable schema/meta assets are byte-identical to 1.25.0;
  provenance constants and exact source locks are updated.
- Typed optional-only requests accept omitted or null params as `{}`. Required
  fields remain mandatory and malformed requests still fail before handlers run.
- Experimental v2 tracks tagged `schema-v2.0.0-alpha.9` in isolation. Entity
  patches retain omitted/null/value and empty replacements; upsert metadata
  objects patch by top-level key without nested merging. Native v2 initialize
  payloads retain extension data through the router, and newer majors negotiate
  to v2. V1 fallback maps shared capabilities without enabling filesystem or
  terminal I/O. Prompt insertion ACKs and message updates remain separate from
  foreground activity completion.
- Subprocess stdout remains readable after `Process.Wait` until explicit
  `Close` or `Shutdown`, retaining a fast peer's final protocol frames.
- Official SDK peers are TypeScript 1.9.0 and Rust 3.4.0. Cross-language
  conformance covers both roles in all four stable-v1 directions; v2 has Go
  wire/loopback coverage, not official SDK v2 interoperability evidence.

See [the alignment notes](docs/schema-sdk-alignment-2026-10.md) for patch semantics
and validation boundaries.

## [1.5.0](https://github.com/caelis-labs/acp-go-sdk/compare/v1.4.1...v1.5.0) (2026-10-11)


### Features

* **protocol:** align schema v1.25.0 and official SDK peers ([#23](https://github.com/caelis-labs/acp-go-sdk/issues/23)) ([89ba067](https://github.com/caelis-labs/acp-go-sdk/commit/89ba067f7fbe5f30ba6658798a6057b98947c4a7)), closes [#22](https://github.com/caelis-labs/acp-go-sdk/issues/22)

## [1.4.1](https://github.com/caelis-labs/acp-go-sdk/compare/v1.4.0...v1.4.1) (2026-10-04)


### Bug Fixes

* **protocol:** align released v1 and v2 schema snapshots ([#16](https://github.com/caelis-labs/acp-go-sdk/issues/16)) ([e66bd43](https://github.com/caelis-labs/acp-go-sdk/commit/e66bd437668611aee269ffa2d8e8bf1d1e55a21a))

## [1.4.0](https://github.com/caelis-labs/acp-go-sdk/compare/v1.3.0...v1.4.0) (2026-09-19)


### Features

* align official ACP schemas and automate releases ([#7](https://github.com/caelis-labs/acp-go-sdk/issues/7)) ([27415db](https://github.com/caelis-labs/acp-go-sdk/commit/27415db1654963b3ac33f2138151bca943ab27ae))

### Protocol and compatibility

- Pin the stable wire schema to official `schema-v1.23.0` and the isolated
  experimental v2 schema to `schema-v2.0.0-alpha.5`, with exact upstream commit
  and SHA256 verification. Stable protocol negotiation remains ACP v1.
- Stable tool calls, updates, and permission requests gain optional programmatic
  `name` fields, with `WithStartName` and `WithUpdateName` helpers. Existing stable
  interfaces remain compatible; custom wire-to-domain mappings need to forward
  the new field to use it.
- Experimental v2 prompt responses now require `messageId`. Agents must return
  the inserted user message ID and echo the user message with the same ID;
  clients reject missing or null IDs. The echo can precede or follow the response.
  Experimental v2 tool-name patches preserve absent, null (clear), and string
  states. These changes remain isolated from the stable root package.
- Validate bidirectional interoperation with the pinned official TypeScript
  SDK v1.4.0 and Rust SDK v2.2.0 across the complete 12-case matrix.

See [the v1.4.0 migration notes](https://github.com/caelis-labs/acp-go-sdk/blob/v1.4.0/docs/upgrading-to-v1.4.0.md)
for downstream integration details.

### Release reliability

- Release Please maintains version metadata and release notes. Every version
  increase requires maintainer approval followed by complete CI, bounded fuzzing,
  and a public API compatibility check before merge and publication.
- Publication verifies that the released Git tree exactly matches the approved,
  tested candidate and attaches validation, API diff, and cross-SDK evidence.
  Published tags are immutable; a fresh public Go Proxy consumer verifies delivery.
- Ordinary PRs do not need to track every main update. Documentation-only changes
  use lightweight checks, and publication does not repeat the full CI matrix.

## [v1.3.0] - 2026-09-11

### JSON-RPC transport

- Added an optional `AcceptNotification` method predicate so unsupported
  notification traffic can be discarded before queue admission. The default
  accepts all notifications. Request dispatch, cancellation, and ordering of
  accepted notifications remain unchanged.
- Added `MaxNotificationBytes` (32 MiB by default) to bound queued and executing
  notification payloads alongside the existing notification count limit.
  Exhaustion closes the connection with `ErrNotificationQueueFull`.

### Maintenance

- Added a security policy covering private vulnerability reporting, version
  support, and the SDK's transport boundary.

## [v1.2.0] - 2026-09-07

### Fixes

- Batch `AfterResponse` callbacks run only after the complete response array
  is written. A bounded callback worker allows reverse requests without
  blocking the receive loop or starving single-worker request handling.
- The upstream drift workflow executes a built binary so the drift exit code
  reaches Issue creation and updates.
- Experimental v2 dispatch preserves structured JSON-RPC errors and cancellation
  codes, rejects request/notification mismatches before invoking handlers, and
  supports elicitation creation/completion and all declared outbound methods.
- Windows stdio retains process handles across Job Object termination and waits
  for the active process count to reach zero before reporting tree shutdown.
- Protocol routing accepts stable v1 initialize envelopes and locks the first
  initialization attempt, rejecting concurrent or repeated initialization.

### Experimental ACP v2

- Added `experimental/v2`, generated from pinned `schema-v2.0.0-alpha.3`.
  The package is draft-only and is not part of the stable root API. It
  implements initialize version pinning, session new/resume/list/close,
  prompt-acceptance ACK, and `state_update` session updates.

### JSON-RPC transport

- Ingress now classifies each NDJSON value as a single JSON-RPC object, a
  non-empty batch, or a malformed raw value. Incoming batches are dispatched
  as logical messages but answered with one response array, and
  `SendTransportFrame` forwards a complete frame so relays can preserve the
  batch boundary.

### Maintenance

- Pinned official Rust SDK interoperability to `v2.1.0`.
- Added `upstream/lock.json` and a scheduled GitHub Action that opens an
  `upstream-drift` issue when official schema or SDK releases move ahead of
  the committed pins.

## [v1.1.0] - 2026-08-29

Formal stable release of the prepared-request lifecycle, response/notification
ordering, lossless compatibility primitives, and cross-platform stdio process
lifecycle introduced across the v1.1.0 release candidates. Code behavior is
unchanged from v1.1.0-rc.4.

## [v1.1.0-rc.4] - 2026-08-28

### Typed dispatch and lossless compatibility

- Generated standard-method dispatchers now reject request/notification
  direction mismatches before parameter decoding, cancellation-state changes,
  or user callbacks. Extension handlers retain their explicit raw-direction
  policy.
- Added `InboundParamsFromContext`, which gives typed and extension handlers a
  defensive copy of the lossless inbound JSON-RPC params without introducing a
  second ingress path.
- Added `AgentSideConnection.SessionUpdateRaw`, a fixed-method escape hatch for
  forwarding future `session/update` variants and content blocks. It validates
  the outer session notification envelope while leaving the update union
  opaque.
- Typed Agent and Client peers are now completely initialized before receive
  workers start, so a callback handling an immediately available first frame
  can safely issue a reverse call through its current-connection context.

### Stdio process lifecycle

- Added `Process.Shutdown(ctx)` and `ClientProcess.Shutdown(ctx)` for graceful
  stdin/connection closure followed by deadline-bounded escalation and waiter
  joining.
- ACP subprocesses now start in an SDK-owned Unix process group or a Windows
  Job Object. Immediate close, shutdown escalation, start-context cancellation,
  and post-exit cleanup terminate inherited descendants without transferring
  ownership of the command's single `Wait` call.
- Windows children are created suspended, assigned to a kill-on-close Job
  Object, and only then resumed, eliminating the post-start containment race.
- Added graceful EOF, forced process-tree, repeated lifecycle, and concurrent
  `Close`/`Shutdown`/`Wait` coverage, including native platform assertions.

### Release engineering and documentation

- Added an exact-commit manual release workflow that creates an annotated tag
  only after the selected `main` commit has a successful push-triggered CI run.
- Updated official GitHub Actions to their Node.js 24-based stable major
  versions.
- Documented the push, CI, tag, Go proxy, and pkg.go.dev publication sequence.
- Improved the package synopsis and project metadata guidance for ACP and
  acp-go-sdk discovery on pkg.go.dev and source hosts.

## [v1.1.0-rc.3] - 2026-08-28

### Windows stdio

- File duplication now obtains the source descriptor through
  `SyscallConn.Control`. This rejects closed files on Windows instead of
  interpreting their `-1` descriptor as the current-process pseudo handle,
  and protects the source file from concurrent close while it is duplicated.

## [v1.1.0-rc.2] - 2026-08-28

### Handler context and wire semantics

- Added `InboundInfoFromContext` so existing raw, extension, and generated
  handlers can distinguish requests from notifications and inspect the
  lossless raw JSON-RPC request ID without adding a second ingress path.
- Added current-connection accessors for agent-side and client-side handlers.
  Shared Agent or Client implementations can now issue reverse calls through
  the connection that delivered the current message instead of retaining a
  global peer.
- Generated session-info updates now preserve the protocol's
  absent/null/value distinction for `title` and `updatedAt`. Presence state and
  generated set/clear/unset methods are available without changing the
  existing pointer fields or wire schema.

### Transport and stdio

- Added `ErrTransportFailure` and `TransportError`, including stable read/write
  operation classification and ordinary error unwrapping. Prepared requests
  continue to report submission certainty independently.
- `transport/stdio.NewAgentConnection` now gives the SDK independently
  closable duplicates of process stdin/stdout. The original process-level
  descriptors remain caller-owned; `DuplicateFile` exposes the same narrow,
  cross-platform primitive to custom stdio servers.

## [v1.1.0-rc.1] - 2026-08-25

### Ordering and stdio

- Changed notification progress signaling from a single buffered token to a
  broadcast generation channel. Concurrent prepared responses waiting for the
  same earlier notification now all resume without serializing response waits.
- ACP child processes started through `transport/stdio` now use
  `HideWindow` and `CREATE_NO_WINDOW` on Windows. Post-exit pipe cleanup is
  idempotent across Windows and Unix, while `Process` remains the sole owner of
  the child command's `Wait` call.

## [v1.1.0-rc] - 2026-08-25

### Prepared request lifecycle

- Added a product-neutral, bounded `PreparedRequest[T]` lifecycle that
  separates request preparation, dispatch, response waiting, cooperative
  cancellation, and local abandon.
- Added a writer-admission linearization point and conservative
  `RequestSubmissionState` errors. Cancellation before writer admission proves
  that no request bytes can be written; invoking the writer permanently marks
  the request as possibly submitted, including zero-byte and partial failures.
  Live or concurrently dispatching requests are classified as pending, never
  as safe to retry.
- Added an optional once-only dispatch abort callback for revoking the exact
  transport used by a blocked write. Transport abort remains distinct from ACP
  `$/cancel_request` and local `Abandon`.
- Added decode-independent response observers covering successful results and
  JSON-RPC errors before typed `Wait` completion. Successful response decode
  failures now have a dedicated `ResponseDecodeError` in the prepared API and
  are never classified as safe to retry.
- Connection shutdown now atomically drains all pending requests, including
  prepared requests without an active waiter.

### Ordering and compatibility

- Added bounded after-response callbacks and response hooks that preserve
  causal delivery between a request response and immediately following
  notifications, including session-scoped routing after `session/new`.
- Prepared response observers reuse the same response-delivery and notification
  ordering path; no alternate JSON-RPC ingress or scheduler was added.
- Existing `SendRequest` and `SendRequestWithResponseHook` now share the new
  lifecycle core while retaining their public success-hook and error behavior.

## [v1.0.1] - 2026-08-24

First stable release from the rebuilt public repository history. It supersedes
v1.0.0 without protocol or API changes.

### Protocol and API

- Stable root package generated deterministically from the pinned official ACP
  v1 schema release `schema-v1.21.0`.
- Schema-formatted integer widths, exact string/number JSON-RPC request IDs,
  lossless `_meta` values, and raw forward-compatible union variants.
- Typed bidirectional Agent and Client dispatch with explicit optional
  capability interfaces.
- JSON-RPC errors expose code, message, and data through `errors.As`.

### Runtime safety

- Bounded frames, pending requests, handlers, notifications, writes, and
  cancellation queues.
- Ordered notifications, concurrent requests in both directions,
  `$/cancel_request`, JSON-RPC `-32800`, idempotent `Close`, and
  context-bounded `Wait`.
- Stable stdio NDJSON transport with explicit executable spawning and drained
  child stderr; protocol stdout remains log-free.

### Release evidence

- Race, static analysis, schema checksum, generator reproducibility, fuzz
  corpus, example build, and fresh consumer-module gates.
- Twelve-case, four-direction interoperability matrix against the pinned
  official TypeScript SDK `v1.4.0` and Rust SDK `v2.0.0`, covering core flow,
  session cancellation, and request cancellation.
