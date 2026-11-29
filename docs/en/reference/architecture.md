# voice-studio-mcp Architecture

> Covers the v0.1.0 line. The "why" of each decision lives in the ADRs
> ([../adr/](../adr/)); this document provides the overall picture and an
> index into those decisions.

## 0. In one sentence

An MCP stdio server that turns an agent-authored, multi-speaker script JSONL
into finished narrated **Japanese** audio (radio drama, audiobook, podcast,
briefing, …) using a local AivisSpeech Engine and ffmpeg —
**judgment and creativity stay on the agent side; deterministic heavy
lifting lives here**. That split drives every design below. (Japanese only —
the engine's voice models are Japanese.)

```
┌────────────────────┐  stdio (JSON-RPC / MCP)
│ Agent              │◄────────────────────────┐
│ (Claude Code etc.) │                          │
│  · script writing  │   ┌──────────────────────┴──┐
│  · casting decisions│  │ voice-studio-mcp (Go)    │
│  · direction        │  │  tools ── synth ── engine │──► AivisSpeech Engine
│  · license review   │  │    │       │        client│    (HTTP 127.0.0.1:10101,
└────────────────────┘   │    │     cache             │     managed child process)
        │ handoff via files│  jobs   workspace        │
        ▼                 │  master ────────────────►│──► ffmpeg
  <workspace>/script/     └──────────────────────────┘
  <workspace>/casting.toml
```

## 1. Process boundaries and trust model

| Boundary | Notes |
|----------|-------|
| stdio | JSON-RPC with the MCP client. **stdout is transport-only**; logs go to stderr / file |
| localhost HTTP | AivisSpeech Engine (our child process in managed mode). Zero external network traffic |
| Child processes | The engine (ADR-0002) and ffmpeg (via the Runner interface). Exit codes and stderr tails surface in structured errors |
| Filesystem | All I/O stays inside workspaces. The root is the agent-prepared `work_dir` (ADR-0010 / ADR-0013: required, with no server default). Since the server works in agent-writable areas, every I/O goes through os.Root kernel containment (symlinks out of the root fail); `ResolveInside` remains a lexical pre-check. A root resolves *its own* path normally, so the workspace base is additionally verified by real path (`makeWorkspaceDir`) — a base that turns out to be a link is refused, because the path is handed to ffmpeg, which resolves it outside any root; the mastered output path is cleared through the root pre-spawn for the same reason |

There are no secrets (no cloud APIs, no auth). The main threat is an
agent's bad arguments writing/deleting outside the workspace — countered by
workspace_id regex validation, path confinement, and a direct-child check
on deletion.

## 2. Package layout and dependency direction

```
cmd (cobra: serve/doctor/version)
 ├─ serve ──► nlink-jp/mcptool (mcptool.New / serve.Run), tools, engine (start and stop)
 └─ tools ──► workspace, engine, script, synth, master, toolerr, config
              jobs  ──► mcptool/job (batch synthesis; lines share [synthesis] concurrency slots)
              synth ──► engine, script, workspace
              master──► script, synth (WAV parsing), workspace
```

- External Go dependencies: `cobra`, `nlink-jp/toml` (strict: an unknown
  key is an error), `nlink-jp/pathguard`, `nlink-jp/mcp` (the MCP
  protocol, both eras; ADR-0016) and `nlink-jp/mcptool` (the tool
  conventions; ADR-0017) only. The engine
  and ffmpeg are **runtime** dependencies, never code dependencies.
- The first skeleton was ported from data-toolbox-mcp; none of it is left.
  Tool registration, argument decoding, errors, serving, job management and
  the work_dir adapter are nlink-jp/mcptool's (ADR-0017), the protocol is
  nlink-jp/mcp's (ADR-0016), and `toolerr` keeps only the code constants.
- SIGINT and SIGTERM are held by `holdSignals` from the engine's start to its
  stop (`serve.Run` releases them once `Serve` returns; ADR-0017).

## 3. Data flow

### 3.1 synthesize_script (the core)

```
script JSONL ─ Parse (full scan, errors collected) ─ casting.Validate (all refs)
    │  any failure → invalid_script / casting_unresolved (details: first 20)
    ▼
per line: cache key (ADR-0004) ─ hit → skip
    │ miss
    ▼
POST /audio_query → override owned keys only (ADR-0003) → POST /synthesis
    ▼
wav/<id>.wav (temp+rename) + cache/index.json updated atomically per line
```

The key property is that validation completes synchronously before
enqueueing: the agent learns about every problem up front instead of
discovering half-failed output thirty minutes later. Jobs run under the
context of `mcptool/job`'s job manager, and the lines of every job share
`[synthesis] concurrency` slots (ADR-0005, ADR-0017).

### 3.2 master

```
verify every line has a WAV (missing → master_incomplete)
 → render one silence WAV per distinct pause value → concat.txt (interleaved)
 → (m4b only) ffmetadata chapters from scene boundaries (precomputed times)
 → single ffmpeg run: concat → loudnorm (-18 LUFS default) → mp3/m4b
 → credits.txt from casting + unverified_models warnings (ADR-0007)
```

### 3.3 Contracts (the agent boundary)

- The **script JSONL schema** (`internal/script.Line`) is canonical; the
  bundled multi-actor-narration skill references it.
- Large inputs (scripts) are passed **by file path**, never inline. Outputs
  return **paths + summaries only** — audio bytes never cross the MCP
  boundary. Both are deliberate token economics.

## 4. Workspace (one work = one workspace)

```
<work_dir>/<id>/
├── script/           script JSONL (agent-authored)
├── casting.toml      casting + license-check record (ADR-0007)
├── dict/words.json   dictionary registration record (idempotency basis)
├── wav/<line_id>.wav per-line output (retakes overwrite by id)
├── cache/index.json  synthesis cache (ADR-0004)
└── master/           finished audio + credits + tmp (concat.txt kept for debugging)
```

Scoping dictionaries, caches, and jobs per work makes parallel productions
and per-work deletion safe.

## 5. Error model

Every tool error is structured `{code, message, details}` JSON (a text
block with isError=true). Principles:

- **code is a stable slug for agent branching** (invalid_script,
  casting_unresolved, engine_unavailable, master_incomplete, …).
- **details carry everything needed to fix the input** (invalid-line lists,
  unmapped speakers, missing line ids, ffmpeg exit code + stderr tail),
  bounded at 20 entries + a truncated flag.
- **message contains the recovery procedure** (e.g. job_not_found says
  "re-run and the cache makes it differential"). Since the callers are
  autonomous agents, error wording is the recovery loop's UX.

## 6. Testing strategy

| Layer | How | Notes |
|-------|-----|-------|
| Unit | `go test ./...` | Passes without AivisSpeech / ffmpeg (org rule). Engine mocked by `enginetest` httptest server (unknown-field responses, fault injection); ffmpeg faked via the Runner interface |
| E2E (mock) | `make test-e2e` | Dummy MCP client harness drives the built binary over stdio; external mode + mock engine + ffmpeg stub covers the full flow |
| E2E (real) | `VOICE_STUDIO_TEST_REAL_ENGINE=1` | Opt-in. Real engine spawn→synthesis→reap (real_engine_test.go) and a full production simulation that casts dynamically from live data through to mp3/m4b (real_engine_full_test.go) |

Structurally, "external mode" (ADR-0002) doubles as the mock-connection
test seam.

## 7. Decision index

| ADR | Decision |
|-----|----------|
| [0001](../adr/0001-aivisspeech-engine-backend.md) | AivisSpeech Engine only in v1 (SBV2 quality under LGPL with official macOS support) |
| [0002](../adr/0002-managed-engine-lifecycle.md) | Managed child-process engine, attach-first |
| [0003](../adr/0003-audioquery-passthrough.md) | AudioQuery as a map passthrough; only the sampling rate is forced |
| [0004](../adr/0004-content-hash-cache.md) | Content-hash cache (pauses excluded, engine version included) |
| [0005](../adr/0005-in-memory-jobs.md) | No job persistence (recovery = cache-backed re-run) |
| [0006](../adr/0006-mastering-pipeline.md) | Concat demuxer + one-pass loudnorm (-18 LUFS); two volume knobs |
| [0007](../adr/0007-license-metadata-as-data.md) | Model terms as human-recorded data carried by the tools |
| [0008](../adr/0008-license-collection-from-manifests.md) | License collection automated from AIVM manifests (declared); verification stays human (verified) |
| [0009](../adr/0009-bundle-skill-with-mcp.md) | radio-drama skill bundled in this repo (contracts evolve in one commit + coherence test) |
| [0010](../adr/0010-agent-prepared-workspaces.md) | Work in the agent-prepared work_dir + os.Root kernel containment + get_usage |
| [0011](../adr/0011-consolidate-skill-into-multi-actor-narration.md) | Skill consolidated into multi-actor-narration (5 formats incl. generalized audio-drama); shipped as a separate release asset |
| [0012](../adr/0012-engine-signature-self-repair.md) | Fix the unsigned-engine launch failure with local self-repair (doctor --fix), not a fork/notarize |
| [0013](../adr/0013-work-dir-contract.md) | The work directory is a required per-call `work_dir`, with no default root |
| [0014](../adr/0014-pathguard.md) | Path judgement is left to nlink-jp/pathguard |
| [0015](../adr/0015-skill-at-root-and-on-every-release.md) | The skill sits at the repository root and ships as `multi-actor-narration-<version>.zip` on every release; tests hold it to the server both ways |
| [0016](../adr/0016-mcp-through-nlink-jp-mcp.md) | The MCP protocol layer is nlink-jp/mcp (both eras) |
| [0017](../adr/0017-tool-conventions-through-mcptool.md) | The tool conventions (arguments, errors, serving, jobs) come from nlink-jp/mcptool |

## 8. Out of scope (deliberately, in v1)

Script conversion / casting judgment (the agent's job); BGM/SE mixing
(post-process in a DAW); voice-model training or cloning; cloud TTS;
streaming playback; Windows/Linux (engine management is OS-specific, so v1
focuses on darwin-arm64).
