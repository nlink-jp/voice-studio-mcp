# ADR-0017: The tool conventions come from nlink-jp/mcptool

| Field | Value |
|-------|-------|
| Status | **Accepted** (2026-11-29) |
| Date | 2026-11-29 |
| Binds | voice-studio-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | Organization ADR-031 (the MCP tool conventions live in one module, and servers stop copying them); issue nlink-jp/voice-studio-mcp#5 |

> The Japanese text (`docs/ja/adr/0017-tool-conventions-through-mcptool.ja.md`) is the source; this is its translation.

## Context

ADR-0016 moved the protocol layer onto nlink-jp/mcp. The conventions above it stayed as copied from data-toolbox-mcp:

- `internal/mcpserver`, `internal/transport` (the mapping of results and errors, the holder of the streams)
- `internal/workdir` (`NewResolver(serverDirs…)`)
- `unmarshalStrict` (encoding/json decoding)
- `internal/toolerr`'s `Error` type
- `internal/job` (the batches of `synthesize_script`; the lines of all jobs share one semaphore)
- the start-up hooks (`notifyContext`, `drainJobs`)

There are seven tools (`get_usage`, `list_speakers`, `register_dictionary`, `synthesize_line`, `synthesize_script`, `check_job`, `master`).

## Decision

Follow mcptool's migration policy (`docs/en/migration.md`, up to v0.1.6).

1. **Registering the tools (policy §2.1)**: `tools.Register(ms, d)` registers `get_usage` and `list_speakers`, which take no arguments, with `mcptool.AddNoArgs` and the other five with `mcptool.Add`, and returns an error. The handlers become named functions (`(*Deps).<tool>`). The schemas stay as they are. `internal/mcpserver` and `internal/transport` go.
2. **The error type (policy §1)**: `internal/toolerr` becomes the code constants only, plus `too_many_jobs` and `shutting_down`, which the job manager now answers with.
3. **Handlers and errors (policy §2.2)**:

   | Case | Now | From here | details |
   |---|---|---|---|
   | A required argument left out (or `null`) | reached the handler and became another error | mcptool's `missing_argument` (`missing required argument "…"`) | `argument: <name>` |
   | `register_dictionary`'s `words` an empty array | `missing_argument` ("words must not be empty") | `invalid_arguments` (message unchanged) | `argument: "words"` |
   | A bad `master` `format` or `output_name` | `invalid_arguments` (no details) | `invalid_arguments` (message unchanged) | `argument: <name>` |
   | `check_job`'s `job_id` empty or whitespace | `job_not_found` | `invalid_arguments` ("job_id is required") | `argument: "job_id"` |
   | An unknown name, a name in another case, a wrong type | `invalid_arguments` (encoding/json's wording; a name in another case passed) | `invalid_arguments` (mcptool's wording) | `argument: <name>` |

4. **work_dir (policy §2.4)**: the resolver is built in `cmd`'s `workDirResolver` as `mcptool/workdir.New(pgwd.Options{Protected: …, RequiredHint: …})`. The protected place (`pathguard.ServerDir(configDir(), "")`) and the `RequiredHint` sentence stay. `workspace` judges a file by the sentence (`why`) of `LocalPath`'s answer alone. `internal/workdir` goes.
5. **Jobs (policy §2.5)**:
   - `internal/job` becomes `Jobs` in `internal/tools/jobs.go`, holding a `job.Manager[Progress]` with `Unbounded`. A batch starts at once without waiting, as now, and the lines of all batches share `[synthesis] concurrency` slots (`Jobs` holds them). Live jobs are held to 128 (there was no limit).
   - Progress (`total`, `done`, `cached`, the failed lines) is reported as a `Progress`. A failed line is recorded and the batch goes on, ending `done`, as now.
   - When the server stops a batch, its started lines finish their writes and the work returns the cancellation, so it is `cancelled`. It was recorded as `failed` (policy §2.5's "returns nil after the cancellation"). The `fatal_error` message stays.
   - `check_job`'s answer is built by `statusOf`, with its fields (`job_id`, `state`, `total`, `done`, `cached`, `failed`, `failures`, `failures_truncated`, `fatal_error`, `started_at`, `finished_at`, `output_dir`) as they are; failures are in line order, at most 20, as now. The instant of `queued` between the submission and its goroutine starting is answered as `running`, as now.
   - A batch that is not accepted is answered `too_many_jobs` or `shutting_down`. The job manager logs (a panic's stack) to the server's log.
   - Each line runs in a goroutine of its own, which mcptool's recover around the batch does not reach. `runLine` catches a line's panic, records it as that line's failure (`internal_error`) and logs the stack.
   - When the stop and a free slot are ready at once, `select` picks either. A line that took its slot after the stop is not started.
6. **Serving (policy §2.3)**: `runServe` starts the engine, then builds the server in `newServer` with `mcptool.New` and runs it with `serve.Run`. The batches are `serve.Options.Background`, with `DrainTimeout` kept at 30 s (`serveOptions`). `Deps.JobCtx` goes.
   - The defer that stops the engine runs after `serve.Run` returns. The lines of a stopped batch are waited for up to 30 s; one still running past that fails when the engine stops (the same order as now).
   - SIGINT and SIGTERM are held by `holdSignals` from the engine's start to its stop (as now). The first one ends whatever is under way (the engine's start-up, the version read, the serving); any later one is absorbed. `serve.Run` releases the signals once `Serve` returns (so a second Ctrl+C ends the process); without the outer hold, a second signal during the drain would end the process before a spawned engine is stopped.
7. **Tests (policy §5)**: the existing tests already call through the server with nlink-jp/mcp's client; the server is now built with `tooltest.Open` and the real `Register`. Added: the three probes and the schema contract, every tool's refusal of an unknown name, refusals compared whole, `check_job`'s answer state by state, the shared line slots and `cancelled` on a stop, a line's panic as its failure (clipped, stack logged), a stopped batch waiting for its line in flight and starting no other, the signals held until the engine is stopped (a real SIGTERM, and an AST check that `sup.Stop` is deferred inside `holdSignals`), the manual's table naming every code (read from the source), the workspace errors' code, and `serve.Options`, the defaults (AST) and the log route. `make test-e2e` (mock engine) passes. Before and after were compared with `mcpsnap` v0.1.6 (before: v0.8.0; after: the `dist/` binary; both with HOME cut off, against a mock engine in external mode that answers `/version` only).
8. **Dependency**: add `github.com/nlink-jp/mcptool` v0.1.6; `github.com/nlink-jp/mcp` becomes v0.4.0.
9. **Version**: a minor bump (v0.9.0).

## What changes outside (from mcptool's detailed design §5.1)

- Argument errors carry `details.argument`. A required argument left out is `missing_argument`; an empty one is `invalid_arguments` (the table in 3). A name in another case is refused.
- A batch the server stopped is `cancelled` (it was `failed`). At most 128 batches are live; beyond that, `too_many_jobs`.
- `<`, `>` and `&` arrive unescaped: as they are, not as `\u003c`, `\u003e`, `\u0026`. The values are the same.
- A result that cannot be encoded and an error with no code are `internal_error`.
- A workspace file that cannot be opened or written, or is missing, is `workspace_failed` (it had no code).
- The manual's error table gains `invalid_arguments`, `missing_argument`, `ffmpeg_failed`, `workspace_failed`, `too_many_jobs`, `shutting_down` and `internal_error` rows.

The only difference `mcpsnap` showed is the argument errors' `details.argument`.

## Defects found (closed by the migration)

- A name in another case was accepted.
- A batch the server stopped was recorded as `failed` (policy §2.5). It is `cancelled`.
- There was no limit on live jobs. It is 128.
- A workspace file error had no code and reached the client as `internal_error`. It is `workspace_failed`; a missing file stays `fs.ErrNotExist` (the same copied defect video-studio-mcp's verification found).
- Codes returned but missing from the manual's table (`ffmpeg_failed`, `workspace_failed`). The rows are added, and the table's test reads `toolerr`'s source. `line_not_found`, declared and never returned, is gone.
- A panic in one line ended the process (the line's goroutine had no recover). It is that line's failure.
- A line that took its slot right after the stop could start. It is not started.
- `check_job` answered an empty `job_id` with `job_not_found`. It is `invalid_arguments`.
- Note: `cancelled` and `shutting_down` happen only at the server's end, after stdin closed; on this stdio server no call can read them. They are fixed so the record is right.

## Consequences

- `internal/tools` keeps only the tools, their checks and how a batch is run (`jobs.go`); `internal/toolerr` only the code constants.
- A defect in the conventions or the job manager is fixed once in mcptool and arrives when the floor is raised.

## Alternatives considered

| Option | Why not |
|---|---|
| Keep `internal/job` | It keeps a copy, and with it the cancellation and limit defects |
| Queue the batches (`Runners`) | It changes today's behaviour (a batch starts at once); synthesis parallelism is set by the line slots |

## References

- Organization ADR-031; nlink-jp/mcptool v0.1.6 `docs/en/migration.md`
- ADR-0016 (protocol layer)
