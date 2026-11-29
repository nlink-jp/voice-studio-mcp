# ADR-0016: The MCP protocol layer becomes nlink-jp/mcp — both eras

| Field | Value |
|-------|-------|
| Status | **Accepted** (2026-11-28) |
| Date | 2026-11-28 |
| Binds | voice-studio-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | Organization ADR-030 (every MCP implementation speaks both eras and takes its protocol layer only from nlink-jp/mcp); issue nlink-jp/voice-studio-mcp#4 |

## Context

`internal/mcpserver`, `internal/transport` and `internal/jsonrpc` were a hand-written stdio MCP server, ported from
data-toolbox-mcp, fixed at 2024-11-05 and speaking the legacy era only (the `initialize` handshake), so a modern-only
client of the 2026-07-28 revision could not reach it. voice-studio-mcp belongs to family C (mcpserver; nlink-jp/mcp's
server-migration §1), whose reference implementation is data-toolbox-mcp (its ADR-0013). The re-measurement of the
real peers (2026-11-27, ADR-030 §7) is recorded in asn-lookup's ADR-0001: Claude Code 2.1.311, gem-agent and lagent
are all dual-era.

## Decision

Follow the common policy (nlink-jp/mcp's `docs/en/server-migration.md`, v0.3.0), with these items for this
repository:

1. **The shape seen from outside stays (policy §2).** *(Replaced by ADR-0017, 2026-11-29: `internal/mcpserver`, `internal/transport` and `internal/job` are gone; the tools and the batches run on nlink-jp/mcptool, which `serve.Run` stops before the engine is.)* `mcpserver.New(name, version, transport, logger)`,
   `RegisterTool`, `Tools`, `SetInstructions`, `RequestMeta`, `WithRequestMeta`, `RawResult` and `ContentBlock` stay;
   nothing is added. `Serve(ctx)` calls `AddTool` in registration order, then `ToolServer.Serve`. A handler's value
   becomes the same content as before; `req.Meta` goes into the ctx.
2. **Transport (policy §2)**: `transport.NewStdioTransport(in, out)` stays as the holder of the two streams (`In`,
   `Out`); its 1 MiB `bufio.Scanner` and read/write code go. `internal/jsonrpc` goes.
3. **Options (policy §2)**: `Workers` 1 (calls were served one at a time, and the engine is one process), `QueueDepth`
   256; the logger is the one `internal/logging` builds, to stderr or the configured log file.
4. **Behaviour that changes (policy §4)**:
   - An unknown tool is -32602 instead of -32601; `ping` gets `{}` instead of -32601.
   - `tools/*` before initialize is -32602, and so are `arguments` that is not an object.
   - A request with `"id":null` gets -32600 (it was silent, as a notification).
   - The line cap goes from 1 MiB to 16 MiB; a line over it gets -32600 and reading goes on (it stopped). A blank line
     is no longer answered (it got -32700).
   - A failed write to stdout stops the server (it was logged and reading went on).
   - A panic in a tool is answered -32603 and the server goes on (it ended the process).
   - The version moves from a fixed 2024-11-05 to legacy negotiation and the modern era.
   - SIGINT and SIGTERM cancel the server's ctx even mid-read, and `Serve` returns within the module's shutdown grace
     (5 s). The old loop looked at the ctx only between lines, so a signal while it waited for input was caught by
     `signal.NotifyContext` and then ignored until stdin closed — and a managed engine was reaped only then. It is
     reaped on the signal now.
5. **Cancellation (policy §5)**: `notifications/cancelled` cancels a synchronous call's ctx (`synthesize_line`,
   `register_dictionary`, `master`), which abandons the engine request in flight or kills the running ffmpeg; the
   module sends no answer for the cancelled call. `synthesize_script` runs as a job under `Deps.JobCtx`, a ctx beneath
   the server's (see the defects), so cancelling the call that submitted it does not stop it; once `Serve` returns
   (a signal, or EOF, after which no client can collect a result) the jobs are cancelled and serve waits up to 30 s
   for the lines in flight before the engine is stopped. Two writes after a cancellation are kept on
   purpose: a line synthesized before the cancellation is written with its cache entry, so the next call finds it
   cached; and `register_dictionary` writes the record of the words the engine already took, so the record and the
   engine agree (the words after the cancellation fail at once without reaching the engine).
6. **Dependency**: `github.com/nlink-jp/mcp` is added.
7. **Version**: minor (v0.8.0).

## Defects found (fixed in their own fix commit)

- **A cancelled `master` would still have placed its master and credits.** Once the module cancels calls, a `master`
  cancelled while its final encode finished went on to place `master/<name>.<format>` and the credits file. The ctx
  is now checked before either is placed (server-migration §5), with a test that fails without the fix.
- **Batch jobs ran under no server ctx.** `Deps.JobCtx` was never set, so it fell back to `context.Background()`:
  a signal never cancelled a running `synthesize_script`, and the managed engine was stopped under it. serve now
  sets it to a ctx beneath the server's, cancels it once `Serve` returns, and waits for the jobs before `sup.Stop`
  (`drainJobs`, `job.Manager.Wait`).
- **A cancelled job was recorded as ended while its lines still ran.** It returned without waiting for the lines in
  flight; it now waits for them. Tests cover both.
- **AGENTS.md and the architecture document left nlink-jp/pathguard out of the dependencies.** It is listed now, with
  nlink-jp/mcp.

## Consequences

- Modern-only clients reach it too; legacy clients are answered as before.
- Tests run through the module's `client` (`internal/mcpserver`, `internal/tools`, `cmd`); a test against the three
  probe clients and a signal test were added. The e2e harness (`e2e/`, `make test-e2e`) opens the binary with the
  module's client instead of writing the handshake itself.

## Alternatives considered

| Alternative | Why not |
|---|---|
| Drop `mcpserver` and register the tools on the module directly | Every tool's and test's registration would change; the thin layer leaves the tools unchanged |
| Discard a line synthesized just before a cancellation | It is a correct, complete line with its cache entry; keeping it saves the next call a synthesis |

## References

- Organization ADR-030, ADR-025
- nlink-jp/mcp v0.3.0: `docs/en/server-migration.md`
- data-toolbox-mcp ADR-0013 (family C's reference implementation)
- asn-lookup ADR-0001 (the re-measured peers)
- Issue nlink-jp/voice-studio-mcp#4
