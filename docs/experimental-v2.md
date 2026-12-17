# Draft ACP v2 (`experimental/v2`)

Draft ACP v2 types and helpers live in the isolated `github.com/caelis-labs/acp-go-sdk/experimental/v2` package.

> [!WARNING]
> `experimental/v2` is generated from a draft upstream schema tag and **is not a stable API**. Types, methods, and wire mappings may change incompatibly between releases. Do not import `experimental/v2` from the stable root `acp` package.

## Pinned identity and validation boundary

<!-- upstream-pins:v2:start -->
| Identity | Pinned value |
|---|---|
| Upstream repository | [`agentclientprotocol/agent-client-protocol`](https://github.com/agentclientprotocol/agent-client-protocol) |
| Schema tag | `schema-v2.0.0-beta.8` |
| Upstream commit | `0514d64fa228df0b9def0446829d49046fc2e0f4` |
| `schema/v2/schema.json` SHA256 | `04366167ae1f978fdc30fb171eddbdb450e85f8d2602871c6b766a74defc124b` |
<!-- upstream-pins:v2:end -->

- Draft v2 tracks tagged `schema-v2*` snapshots recorded in [`schema/v2/lock.json`](../schema/v2/lock.json) and [`upstream/lock.json`](../upstream/lock.json), never unpinned commits on upstream `main`.
- Generated stable code in the root `acp` package uses [`schema/schema.json`](../schema/schema.json) only; `schema.unstable.json` and v2 schemas are never merged into the stable package.
- `experimental/v2` typed dispatch, decoding, and lifecycle have dedicated Go loopback coverage as well as an independent four-direction official TypeScript/Rust interoperability gate (52 draft v2 contract cases and 21 v2 wire receiver probes, plus opt-in unstable MCP-over-ACP probes; see [`interop/README.md`](../interop/README.md)). Passing draft v2 interop does not make `experimental/v2` a stable API.

## Typed connection negotiation

Use `NegotiateAgentStdio` with both Agent implementations to serve v1 and v2
from one stdio entry point. A valid initialize request selects the typed
dispatcher. Earlier notifications and unsolicited responses are ignored, and
invalid requests leave room for a valid initialize. The selected dispatcher
admits Session work after it writes the successful initialize response. Go's
stable v1 transport continues to accept v1 batches and IDs.

Use `NewClientSideConnectionView` on a shared SDK connection and call
`Negotiate` to offer v2 with a stable fallback. The reader applies the chosen
envelope rules as soon as it receives the matching, valid response. Route
inbound v2 methods to the view's `Handle` using `ProtocolVersion`. An optional
delivery callback can apply the initialization result before later
notifications run. Stable-only callers can keep the original v1 constructors.

## Draft v2 protocol semantics covered

- **Authentication status:** Agents that implement `AgentAuthStatus` advertise `capabilities.auth.status: {}` during initialization. Clients query those agents with `AuthStatus` and can implement `ClientAuthStatusUpdate` to receive full connection-wide snapshots. Omitted or null `status` means the capability is unavailable. Unknown state strings are retained on the wire and clients treat them as `unknown` when making sign-in decisions.

- **Session options:** Implement `AgentSessionOptions` and advertise `capabilities.session.options: {}` to support read-only previews and initial `configOptions` on new and resume. The v2 snapshot can include advisory `availableCommands`. Initial values use explicit `id`, `boolean` or extension types. Stable v1 uses modes and a string value fallback instead.
- **Session titles:** Agents that implement `AgentSessionTitle` advertise `capabilities.session.title: {}` during initialization. Clients can call `SetSessionTitle` for existing sessions, including closed sessions, and use the stored title from the response. Omitted or null `title` in the capability object means rename is unavailable. Agents can still report titles through `session/list` and `session_info_update`.
- **Usage counter patches:** In beta.6, `UsageUpdate` and `SessionUsageUpdate` use `*uint64` for `Used` and `Size`. Omission keeps the last value, JSON null clears it, and a concrete value replaces it, including zero. Use `UsedState` and `SizeState` to distinguish the three states. Existing full beta.5 counter reports still decode, and beta.5 receivers require both concrete counters.
- **`session/prompt` and session state updates:** `session/prompt` returns the required `messageId` of the user message inserted into the conversation; the matching user-message update may arrive before or after that response. `running`, `idle`, `requires_action`, and `unknown` are `session/update` states.
- **Discriminated `AvailableCommands`:** V2 new/resume responses expose optional `AvailableCommands`. Each command is a discriminated union: use its `Command` branch with `type: "command"`, or preserve unknown kinds through the raw `Other` branch. Omission, an empty array, `null`, or a non-array value advertises no initial commands; malformed entries are skipped while valid entries retain their order and command input extensions. Sending an empty list omits the optional field and never emits `null`. Later `available_commands_update` notifications replace the list; an empty array clears it.
- **Tri-state tool-call `name`:** In v2, tool-call updates distinguish omission, explicit `null` (clear), and a string (replace) through generated `NameState`, `SetName`, `ClearName`, and `UnsetName` methods.

## Alignment and migration history

- [Alignment notes (2026-11-24)](schema-sdk-alignment-2026-11-24.md)
- [Alignment notes (2026-11-22)](schema-sdk-alignment-2026-11-22.md)
- [Alignment notes (2026-11-19)](schema-sdk-alignment-2026-11-19.md)
- [Alignment notes (2026-11-13)](schema-sdk-alignment-2026-11-13.md)
- [Versioned interop follow-up (2026-11-13)](versioned-interop-2026-11-13.md)
- [Alignment notes (2026-11-04)](schema-sdk-alignment-2026-11-04.md)
- [Alignment notes (2026-10-29)](schema-sdk-alignment-2026-10-29.md)
- [Alignment notes (2026-10)](schema-sdk-alignment-2026-10.md)
- [v1.5.0 migration notes](upgrading-to-v1.5.0.md)
- [v1.4.0 migration notes](upgrading-to-v1.4.0.md)
