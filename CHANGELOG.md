# Changelog

All notable changes to this project are documented here. The format is
based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.9.1] - 2026-12-31

### Fixed

- Release archives no longer contain the absolute paths of the machine that built
  them (`go build -trimpath`), and `make verify-release` refuses an
  archive that does.
- Linux archives record `root:root` as the owner of every file. They named the
  account that built them.
- Built with Go 1.27.5, which `go.mod` now requires (it was 1.25). The
  published binaries were built with Go 1.27.4, whose standard library has
  GO-2026-7037, GO-2026-7038, GO-2026-7039, GO-2026-7049, GO-2026-7051 and
  GO-2026-7052.

## [0.9.0] - 2026-11-29

### Changed

- **The MCP tools run on the organization's tool-conventions module,
  nlink-jp/mcptool** (ADR-0017, organization ADR-031): arguments are decoded
  before a tool runs, the server is run by mcptool's `serve.Run`, the
  `synthesize_script` batches by mcptool's job manager (the lines of all
  batches still share the `[synthesis] concurrency` slots), the work_dir
  resolver is mcptool's, and the error type is mcptool's. What a client sees:
  - **Argument errors name the argument** in `details.argument`. A required
    argument left out (or `null`) is `missing_argument`; an empty `words`
    is `invalid_arguments` (it was `missing_argument`); an empty `job_id`
    is `invalid_arguments` (it was `job_not_found`).
  - An unknown name, a name in another case or a wrong type is worded
    `unknown argument "…"` / `argument "…" must be …`.
  - **A batch the server stopped is `cancelled`** (it was `failed`); at
    most 128 batches are live (`too_many_jobs` beyond).
  - `<`, `>` and `&` arrive unescaped in results and error texts.
  - The `work_dir_required` message is unchanged.

### Fixed

- A name in another case was accepted as the declared one.
- A batch the server stopped was recorded as failed, and there was no limit
  on live batches.
- A workspace file that could not be opened or written, or was missing, came
  back with no code; it is `workspace_failed`.
- `ffmpeg_failed` and `workspace_failed` were returned but missing from the
  manual's error table; `line_not_found` was declared and never returned, and
  is gone.
- A panic in one line of a batch ended the process; it is that line's
  failure, `internal_error`, with its stack in the log.
- A line that took its slot just as the server stopped could still start;
  it is not started.
- A second SIGINT or SIGTERM while the batches drained ended the process
  before a spawned engine was stopped, and so did one after the engine came
  up but before serving began — leaving the engine running. Both signals are
  now held from the engine's start to its stop, as they were before the move.
- An error with no code came back as plain text, and a result that could
  not be encoded as a JSON-RPC error. Both are `internal_error`.

### Dependencies

- `github.com/nlink-jp/mcptool` v0.1.6 is added; `github.com/nlink-jp/mcp`
  becomes v0.4.0 (mcptool requires it).

## [0.8.0] - 2026-11-28

### Added

- **The MCP server speaks both eras of the protocol** (ADR-0016): the
  2026-07-28 revision, whose clients probe with `server/discover`, as well as
  the earlier `initialize` handshake (2025-11-25, 2025-06-18, 2024-11-05; it was
  fixed at 2024-11-05). The protocol layer is now the organization's shared
  module nlink-jp/mcp (organization ADR-030); the tools, their results and the
  instructions are unchanged.

### Changed

- Protocol details now follow the module:
  - an unknown tool is -32602 (it was -32601); `ping` is answered `{}` (it was
    -32601);
  - `tools/list`, `tools/call` and unknown methods before `initialize` are
    refused with -32602;
  - `arguments` that is not an object is refused with -32602;
  - a request with `"id":null` gets -32600 (it was silent, as a notification);
  - a line may be up to 16 MiB (it was 1 MiB); a longer one gets -32600 and
    reading goes on (it stopped the server); a blank line is skipped (it got
    -32700); a batch gets -32600; a line that is not JSON is answered
    "parse error";
  - a failed write to stdout stops the server (it was logged and reading went
    on);
  - a panic in a tool is answered -32603 and the server goes on (it ended the
    process);
  - up to 256 calls wait behind a running one; more are refused with -32603
    "server busy";
  - `notifications/cancelled` now cancels a synchronous call, which is not
    answered; a `synthesize_script` job is not cancelled with the call that
    submitted it;
  - SIGINT and SIGTERM end the server even while it waits for input, within
    the module's shutdown grace (5 s), and a managed engine is reaped then; a
    signal used to wait for stdin to close.

  Requests piped in are still all answered before the server exits at end of
  input.

- `make package` runs `govulncheck ./...` first (`make vuln`) and stops on a
  finding, so a release cannot be built past one.

### Fixed

- A `master` cancelled as its final encode finished would still have placed
  the master and its credits; a cancelled master places nothing.
- A signal did not cancel a running `synthesize_script`: its jobs ran under no
  server ctx, and the engine was stopped under them. The server now cancels its
  jobs on its way out and waits for the lines in flight before it stops the
  engine.

## [0.7.0] - 2026-11-04

### Changed

- **The skill ships on every release, as `multi-actor-narration-vX.Y.Z.zip`**
  (#3, ADR-0015). It had reached only v0.4.0 and v0.4.1, so the seventeen
  releases since carried no skill, and a skill installed from a release still
  taught `workspace_root`. The zip's root is the skill folder, the layout the
  app's skill registration accepts; the `.skill` package name is retired.
  `make package` builds it, and `make verify-release` refuses a release whose
  skill zip is missing, holds anything but the tracked skill files, differs
  from them, or comes from a dirty tree.
- **The skill moved to the repository root** (`multi-actor-narration/`,
  organization ADR-027), and `make test` runs the organization's skill
  validator. `skills/build.sh` is removed.
- `make install-skill` unpacks the built zip instead of copying the source
  tree.
- The README's skill section says how each caller installs it: the app's
  skill registration, `~/.claude/skills/`, and the gem-agent and lagent skill
  directories (copied, not linked).

### Fixed

- **Three format templates could not be used as written.** audio-drama's and
  talk-podcast's scripts used the style おちつき for a character whose casting
  entry did not map it, and panel-discussion's script used 専門家C, whom the
  casting template left commented out; copied as they were, all three stopped
  at `casting_unresolved`.

### Tests

- `internal/tools/skill_test.go` holds the skill to the server in both
  directions: every backticked snake_case identifier, and the key of every
  backticked `key: value` example, must be a registered tool, a schema
  property, a `toolerr` code or a json/toml tag of the server's own types;
  retired names stay absent; the templates and the Markdown script examples
  parse with `internal/script`, and each script resolves against its casting
  table.

## [0.6.4] - 2026-11-04

### Changed

- **The config file and the casting table are read by nlink-jp/toml** (v0.1.1)
  instead of the third-party `BurntSushi/toml`, so the server carries no TOML
  code from outside the organization. Both read as before: unknown keys are
  still refused, and the removed `[workspace] workspace_dir` is still named
  with what replaced it.

## [0.6.3] - 2026-11-04

### Security

- **Checking that `work_dir` is writable no longer writes anything.** The
  check comes from nlink-jp/pathguard, now v0.3.1 (nlink-jp/pathguard#1). It
  used to create and remove a probe file by name after judging the directory
  by name, so a path component swapped for a link in between could put the
  probe inside a protected place. It is now `access(2)` (`W_OK|X_OK`),
  which writes nothing.

### Tests

- `make test-e2e` runs again. The harness still wrote `[workspace]
  workspace_dir`, which the server has refused at load since ADR-0013, so both
  mock-engine tests failed at initialize. Every call now names `work_dir`, and
  the spawned server gets a temporary `HOME`; the full flow checks that the
  master's private directory landed there, not in the user's cache. The
  real-engine tests keep the user's `HOME`, where AivisSpeech Engine finds its
  voice models.

### Internal

- The dormant Linux packaging path (`PLATFORMS` lists darwin/arm64 only, so
  no Linux archive has been published) archives with `COPYFILE_DISABLE=1 tar
  --no-xattrs`, and `make verify-release` judges any Linux archive `PLATFORMS`
  lists: no AppleDouble or other macOS metadata members, no extended attributes
  as pax headers, and exactly the canonical binary, `README.md` and `LICENSE`.
- The Linux-archive check in `make verify-release` reads each archive's pax
  headers with Python's `tarfile` instead of grepping the decompressed stream,
  which also matched file text that names the keywords (a bundled CHANGELOG,
  for one).

## [0.6.2] - 2026-09-22

### Security

- **Files in the workspace could steer ffmpeg outside it.** A line WAV replaced
  by an ffconcat list naming an in-workspace link put the outside file into the
  master, and a caller writing into the workspace during a render could rewrite
  the concat list (10 of 10 runs) or plant a link where ffmpeg wrote the master
  (measured with ffmpeg 9.0.2). Silences, the concat list, chapters and the
  master are now made in a private directory outside the workspace — under the
  user cache directory, which the agent sandboxes' write lanes cannot write
  (their `$TMPDIR` they can) — and only
  the master is placed in the workspace through its root (a link at its name is
  replaced, not followed). Each list entry is read as WAV only, over the `file`
  protocol only, and a refused entry fails the master (`-xerror`) instead of
  cutting it short.
- A path holding a control character is no longer written into the concat list.

### Changed

- Nothing is left under `master/tmp`; an older version's leftovers there are
  removed. A master's private directory more than a day old (a server killed
  mid-master) is removed by the next master.
- A line WAV ffmpeg reports an error in part-way (a broken file placed by
  hand) now fails the master with `ffmpeg_failed` instead of leaving a gap in
  it (`-xerror`); re-synthesize that line.
- nlink-jp/pathguard v0.3.0.

## [0.6.1] - 2026-09-22

### Security

- **Every file the server reads from a workspace is judged before it is
  read.** A script or casting table that is a `.env`, lies in this server's
  config directory, or is where a link directly inside a credential directory
  points (a workspace can contain each) was read: its contents came back in
  the parse error (`unknown keys: [SECRET]`, `invalid character 'S'`), and the
  answer differed from the one for a missing file. A link planted at
  `wav/<id>.wav` reached such a file through `master` too. Each is now refused
  with `path_not_allowed` — a refused line WAV counts as missing — the same
  answer whether or not the file is there (ADR-0014, amendment).
- A link planted at `dict/words.json` or `cache/index.json` to a JSON file on
  the floor is no longer loaded and written back into the workspace as an
  ordinary file.

### Changed

- Every read is judged, a path once per step (a queued job judges again): a
  300-line `master`, or the reply to a cached 300-line `synthesize_script`,
  spends about 0.6 s more on it, and the job as much again.

## [0.6.0] - 2026-09-22

### Changed

- **Path judgement moved to [nlink-jp/pathguard](https://github.com/nlink-jp/pathguard)**
  (ADR-0014). `internal/workdir` is now an adapter onto it; the resolver is
  built with `workdir.NewResolver(serverOwnedDirs()...)`. Places are compared by
  file identity and by names folded the way the disk folds them, instead of by
  name.
- A `work_dir` is now **refused** in the real places under your home from the
  list gem-agent and lagent use (newly `~/.kube`, `~/.config/gh`, `~/.azure`,
  `~/.terraform.d`, `~/.gemini`, `~/.config/mcp-bridge`, `~/.netrc`, `~/.npmrc`,
  `~/.pypirc`, `~/.git-credentials`, `~/.vault-token`, `~/.docker/config.json`,
  `~/.claude.json`, `~/.bash_history`, `~/.zsh_history`), under every spelling of
  any refused place (another case, a link, a firmlink), wherever a link directly
  inside one of those directories points, in the account's own home too when
  `$HOME` names another, in Linux `/etc`, and whenever the home directory cannot
  be determined. `work_dir_denied` carries `reason` in its `details`.

### Security

- **The workspace directory is judged, not only `work_dir`.** `work_dir=~/.config`
  with `workspace_id=gh` made the workspace `~/.config/gh`, a credential
  directory, and audio was written into it. `<work_dir>/<workspace_id>` is now
  refused with `work_dir_denied` wherever `work_dir` itself would be. The hole
  was present since the work-directory contract (ADR-0013).
- A path holding a NUL byte is refused (pathguard v0.2.0).

### Fixed

- **`make verify-release` now fails closed.** Its last block chained unzip, the
  packaged binary's `--version` and `spctl` with `&&` and ended the whole chain
  in `|| true`, so a zip that did not unpack or a binary that did not run exited
  0 and the upload proceeded. Each step is now judged on its own, the packaged
  binary's `--version` must contain the tag being released, and only the
  informational `spctl` line may be ignored. Matches the org template
  (CONVENTIONS.md §Code Signing → Verifying a release).

### Tests

- The per-tool contract tests fail when no tool is registered. They loop over
  the registered tools, and with an empty list every one of them passed without
  examining anything.

## [0.5.6] - 2026-09-21

### Security

- **`work_dir` may no longer be this server's own config directory.**
  Organization ADR-021 §4 closes the work-directory checks with "not a system
  location … and not the server's own config or state directory" →
  `work_dir_denied`, and the resolver has carried a `Denied` list for exactly
  that — but nothing populated it here, so it ran as its zero value. A caller
  could pass `work_dir = ~/.config/voice-studio-mcp` and have the server
  create workspaces, synthesis caches and mastered output in among its own
  configuration, on a model's say-so. `~/.config/voice-studio-mcp` and
  everything under it is now refused. The path comes from the same expression
  `resolveConfig` searches, so the denial cannot drift away from the location
  it protects, and the resolver is built in one place (`workDirResolver()`)
  that every tool reaches through `tools.Deps`.

## [0.5.5] - 2026-09-21

### Security

- **A symlink planted where the workspace goes no longer redirects the whole
  production outside `work_dir`.** The server opens each workspace as a
  containment root, but a root resolves its own path normally: if something had
  already put a symlink at `<work_dir>/<workspace_id>` — another tool with write
  access to `work_dir`, or code in a sandbox — every read and write, including
  the synthesized WAVs and the mastered file, landed in the link's target while
  every result reported success and printed a path under `work_dir`. The
  workspace directory is now created through a root on `work_dir` and then
  checked by real path; a workspace that turns out to be a link is refused,
  naming the id and what it resolved to.
- **A symlink at the output path no longer gets its target overwritten by the
  master.** ffmpeg opens the mastered file itself and cannot inherit the
  containment root, so a link left at `master/<name>.<format>` was followed and
  whatever it pointed at was overwritten with the audio. The path is now cleared
  through the workspace root before ffmpeg is spawned, which removes the link
  and not its target, so mastering always creates the file fresh.

## [0.5.4] - 2026-09-21

### Fixed

- **A file that is not in the workspace is reported with the path that was
  looked at.** The error used to read `openat narration.wav: no such file or
  directory` — a name relative to a directory the message did not mention. The
  workspace is a level below the `work_dir` the caller names, which is not where
  an agent naturally puts a file; the same bare sentence in voice-scribe sent a
  real agent off inventing a directory (2026-09-14). That fix reached the
  scribes and image-forge and not this server, which shares a workspace with
  video-studio-mcp. Every workspace file operation now names the absolute path and says
  what the name is relative to.

### Documentation

- The English architecture and setup references, `samples/README.md` and the
  bundled skill's argument hint still named `~/.voice-studio` and
  `workspace-root`; the Japanese references had been corrected and these had not.

## [0.5.3] - 2026-09-14

### Added

- `TestEveryRequiredNameIsDeclared` — a schema that lists a name in `required`
  without declaring it in `properties` makes a strict client refuse the whole
  tool list (Vertex AI: "schema at top-level requires unspecified property").
  data-toolbox-mcp shipped exactly that and broke a session outright; the
  existing contract test checked declared ⇒ required only, so the fleet is
  pinned in both directions now.

## [0.5.2] - 2026-09-14

### Fixed

- **The bundled `multi-actor-narration` skill still taught `workspace_root`.**
  It is installed into the agent's own skill directory and read as instruction,
  so a stale argument there is not a documentation wart — it told the agent to
  make a call 0.5.0 refuses, described the argument as optional, and named
  `~/.voice-studio` as the fallback. All eight files now teach `work_dir` as
  required with no default.
- **The initialize `instructions` field never mentioned `work_dir`.** It is the
  first thing the model reads about this server — before any tool list — and it
  still described "a workspace directory you prepare" while every tool required
  an argument it did not name. It now states the contract: `work_dir` is the
  absolute path of a directory you can read back, required, with no default.

### Added

- `TestInstructionsNameTheWorkDirContract` — the schema and description tests
  walked `tools/list`; nothing walked what `initialize` returns (ADR-0013).
- `TestSkillNamesNoRetiredArgument` / `TestSkillTeachesWorkDirAsRequired` —
  every existing skill test checked that something is present; none checked
  that a retired thing is absent, which is how the skill drifted.

## [0.5.1] - 2026-09-13

### Fixed

- **The `~/.voice-studio` root was announced as gone in 0.5.0 but was still
  half there**: `[workspace] workspace_dir` still decoded into a field no tool
  read, `doctor` still created and reported the directory, and
  `config.example.toml` still offered the key. It is gone, and a config still
  carrying it now fails to load naming `work_dir` as the replacement.
- The README workspace layout, the architecture reference and the setup
  walkthrough (both languages) still showed `~/.voice-studio/<workspace_id>/`
  and ran `synthesize_script` without a `work_dir` — which 0.5.0 refuses. They
  use a caller-prepared directory throughout.

### Added

- A contract test walking every registered tool: no retired name in a schema or
  a description, and `work_dir` required wherever it is declared. ADR-0013
  asked for this test and the release shipped without it.

## [0.5.0] - 2026-09-13

### Changed

- **Breaking: `workspace_root` is now `work_dir`, required by every workspace
  tool** (`synthesize_script`, `synthesize_line`, `register_dictionary`,
  `master`). It means the absolute path of a directory the caller can read back;
  the workspace is `<work_dir>/<workspace_id>/`. A call still sending
  `workspace_root` (or `workspaceRoot` / `workspace_dir`) is refused with
  `work_dir_required` naming the replacement. See
  [ADR-0013](docs/en/adr/0013-work-dir-contract.md); organization ADR-021.
- **Breaking: the `~/.voice-studio` default root is gone.** Omitting the argument
  used to write there, which no calling agent can open: the synthesis succeeded
  and the path it returned did not. Anything already in `~/.voice-studio` is left
  alone.
- A runtime may supply the directory instead of the model: the server reads
  `_meta["jp.nlink/work_dir"]` when the argument is absent. The argument wins.

### Added

- `work_dir_required`, `work_dir_invalid`, `work_dir_not_found`,
  `work_dir_not_writable`, `work_dir_denied` — five codes that say which part of
  the contract failed. The work directory must already exist (the server does not
  create it), be writable, and not be a system or credential location.

## [0.4.6] - 2026-08-31

### Changed

- The `workspace_root` argument now says plainly that the caller should pass a
  root it can read back: every result is returned as a path under that root, so
  a workspace the caller cannot open leaves it holding a path to nothing. Text
  only — the behaviour is unchanged.

## [0.4.5] - 2026-07-26

### Fixed

- **`--version` now works.** The binary only implemented a `version`
  subcommand, so `voice-studio-mcp --version` failed with "unknown flag" — and
  the shared org homebrew formula template tests exactly that invocation, so
  `brew test voice-studio-mcp` failed. `rootCmd.Version` is now set, which
  makes cobra provide the flag. The `version` subcommand is unchanged, and both
  spellings print the identical string (bare version, no "<name> version "
  prefix).

## [0.4.4] - 2026-07-12

### Changed

- **`LICENSE` is now bundled** in the release archive alongside `README.md`,
  per `nlink-jp/.github` CONVENTIONS.md §Release Archive Standard. The archive
  name (`voice-studio-mcp-vX.Y.Z-darwin-arm64.zip`) and canonical in-archive
  binary name were already compliant. v1 targets macOS Apple Silicon only, so
  it already shipped **darwin/arm64 only** (no Intel / universal / Linux /
  Windows) — unchanged.
- **darwin code-signature identifier** is now explicitly pinned to the
  canonical `voice-studio-mcp` via `codesign -i`.
- **Dropped the `-s -w` linker strip flags** from `LDFLAGS`, aligning with the
  org-standard build flags (darwin-only, so purely a consistency change).

No change to the binary's behaviour — a packaging / build-config release.

## [0.4.3] - 2026-07-05

### Fixed

- `doctor` reported the engine signature state with a static message
  ("unsigned / mismatched nested signatures") even when the signature
  verifies and only the download quarantine flag is set. It now reports
  the conditions actually detected: `NG` when the signature fails to
  verify, `warn` when it verifies but is quarantined, `ok` otherwise.
  (Verified on a real install: `doctor --fix` cleared quarantine on 2520
  files and idempotently re-signed 107 Mach-O files with the signature
  still verifying and the engine unaffected.)

## [0.4.2] - 2026-07-05

### Added

- `doctor --fix` repairs a managed AivisSpeech Engine that macOS refuses to
  launch (ADR-0012). The engine ships as an unsigned/un-notarized PyInstaller
  bundle whose nested libraries carry mismatched TeamID signatures; modern
  macOS kills it at load time, and stripping quarantine alone is not enough on
  some machines. `--fix` strips quarantine and ad-hoc re-signs every Mach-O in
  the engine subtree inside-out so signatures are uniform — automating the
  proven manual fix. Bare `doctor` detects and reports the condition read-only;
  `--fix` mutates the install (re-run after each AivisSpeech update). Chosen
  over forking/notarizing or reimplementing the engine (see ADR-0012).
- The engine supervisor's spawn-early-exit error now points at `doctor --fix`.

## [0.4.1] - 2026-07-05

### Changed

- Documentation and capability strings now describe voice-studio-mcp as a
  general **multi-speaker Japanese** narrated-audio server (radio drama,
  audiobook, podcast, panel, briefing, …), not a radio-drama-only tool, and
  **state the Japanese-only limitation explicitly** — the AivisSpeech Engine's
  voice models are Japanese, so other languages are not supported. Updated
  README/README.ja, the MCP `instructions` field + `get_usage` manual, the CLI
  `--help`, AGENTS/CLAUDE, and the setup/architecture reference docs. (Also
  fixed the stale "Go 1.23+" build requirement in the setup guide → 1.25+.)

## [0.4.0] - 2026-07-05

### Added

- `.skill` packaging (ADR-0011): `skills/build.sh` + `make package-skill`
  produce `dist/multi-actor-narration.skill` — a zip whose top-level entry
  is the skill directory. Attached to releases as a **separate asset** next
  to the MCP binary, so users without the repo can import the skill directly.

### Changed

- **Bundled skill consolidated into `multi-actor-narration`** (ADR-0011),
  adopted from the `magifd2/claude-skills` experiment. One router skill now
  covers five formats over the same voice-studio pipeline: talk-podcast,
  panel-discussion, news-briefing, lesson-narration (document/theme →
  multi-speaker explainer audio) and **audio-drama** — the generalized
  successor of radio-drama (novel/script → narrated audio drama / audiobook,
  with the novel-works-specific coupling removed).
  - **BREAKING**: the skill command name changed —
    `/radio-drama` → `/multi-actor-narration`. Its description carries the
    朗読 / ラジオドラマ / オーディオブック / novel / manuscript triggers so
    equivalent requests still route to it.
- `skills/skills_test.go` now aggregates the whole multi-file skill (SKILL.md
  router + `_shared/*.md` + `<format>/FORMAT.md`) for the tool/error/schema
  coherence checks, and asserts exactly one frontmatter `SKILL.md` (the
  packaging invariant a nested manifest would violate).

### Removed

- The standalone `radio-drama` skill; its capability lives on as the
  `audio-drama` format of `multi-actor-narration`.

## [0.3.0] - 2026-07-05

### Added

- Agent-prepared workspaces (ADR-0010, settled in issue #1): every
  workspace tool accepts an optional `workspace_root` — the absolute
  path of a directory the agent created in its own writable area —
  so sandboxed MCP clients whose writes are restricted to the project
  tree can use the server. Stateless per-call parameter; the default
  root and existing calls are unchanged.
- `get_usage` tool returning the embedded operating manual (workspace
  model, production flow, script schema, recovery table), advertised
  via the MCP `instructions` field on initialize; pinned to the real
  tools/errors/schema by coherence tests.

### Changed

- All server I/O inside workspaces is kernel-contained via `os.Root`:
  symlinks leaving a workspace fail with `path_not_allowed` (the
  confused-deputy defense required once workspaces became
  agent-writable). ffmpeg inputs are re-verified as regular files
  immediately before spawn.
- Go toolchain floor raised from 1.23 to 1.25 (os.Root convenience
  APIs).

## [0.2.0] - 2026-07-04

### Added

- License collection workflow (ADR-0008): the engine's `/aivm_models`
  endpoint exposes author-declared license text embedded in AIVM
  manifests, so collection is now automated while verification stays
  human.
  - `list_speakers` reports a three-valued `license.status`:
    `verified` (human-reviewed config entry) / `declared` (manifest
    text present, name and credit extracted heuristically) /
    `unverified`. Falls back gracefully on engines without
    `/aivm_models`.
  - New `licenses` subcommand: overview table, `--full <speaker_uuid>`
    to read the full declared terms, and `--toml` to generate
    `[[speaker_metadata]]` skeletons (with a REVIEW note) for
    unreviewed speakers.
- Bundled `radio-drama` Claude Code skill (ADR-0009): the operational
  form of the agent workflow, installed via `make install-skill`;
  `skills/skills_test.go` pins skill/server coherence (tool names,
  error codes, schema fields) so they cannot drift.

## [0.1.0] - 2026-07-04

### Added

- Initial implementation: MCP stdio server that gives AI agents
  (Claude Code / Cowork) local speech-synthesis capabilities for
  radio-drama / audiobook production, backed by AivisSpeech Engine
  (VOICEVOX-compatible HTTP API).
- Six tools:
  - `list_speakers` — installed voice models + styles, joined with
    hand-maintained license metadata (`[[speaker_metadata]]` config).
  - `register_dictionary` — work-specific pronunciation dictionary
    (proper nouns), idempotent via a per-workspace record.
  - `synthesize_script` — batch synthesis of a script JSONL (async job,
    content-hash cache re-synthesizes only changed lines).
  - `synthesize_line` — synchronous single-line retakes and voice
    auditioning (`style_id` override).
  - `check_job` — job progress with per-line structured failures.
  - `master` — ffmpeg concat with per-line pauses, one-pass loudnorm,
    mp3/m4b (scene-boundary chapters), credits file generation with
    unverified-license warnings.
- Engine lifecycle supervision: managed mode spawns/reaps the engine
  (attach fallback prevents double-spawn); external mode for tests and
  manually started engines.
- Workspace scoping (one work = one workspace) with path-traversal
  defenses; canonical script JSONL schema
  (`id/scene/speaker/text/style/intensity/speed/pause_after_ms`) and
  casting table (`casting.toml`).
- `doctor` subcommand (config / engine / ffmpeg / workspace checks).
- Hermetic test suite: httptest mock engine + fake ffmpeg runner; e2e
  harness driving the built binary over stdio (`make test-e2e`); opt-in
  real-engine e2e including a full production simulation
  (`VOICE_STUDIO_TEST_REAL_ENGINE=1`).
- Per-line `volume` (engine `volumeScale`) with `synthesis.default_volume`
  config; part of the synthesis cache key.
- Documentation set: architecture reference, setup guide, and seven ADRs
  recording design rationale, mirrored in `docs/{en,ja}/`.
- Agent workflow guide (`docs/{en,ja}/reference/agent-workflow*.md`) — the
  10-step procedure Claude Code / Cowork follows from manuscript to
  mastered audio, with direction guidelines, error dispatch table, and
  human checkpoints — plus `samples/` (manuscript, reference script,
  casting template).

### Changed

- Default mastering loudness target lowered from -16 LUFS to -18 LUFS
  (audiobook range) after listening feedback; configurable via
  `master.loudnorm_i`.

[0.9.1]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.9.1
[0.9.0]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.9.0
[0.8.0]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.8.0
[0.7.0]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.7.0
[0.6.4]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.6.4
[0.6.3]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.6.3
[0.6.2]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.6.2
[0.6.1]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.6.1
[0.6.0]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.6.0
[0.5.6]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.5.6
[0.5.5]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.5.5
[0.5.4]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.5.4
[0.5.3]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.5.3
[0.5.2]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.5.2
[0.5.1]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.5.1
[0.5.0]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.5.0
[0.4.6]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.4.6
[0.4.5]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.4.5
[0.4.4]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.4.4
[0.4.3]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.4.3
[0.4.2]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.4.2
[0.4.1]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.4.1
[0.4.0]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.4.0
[0.3.0]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.3.0
[0.2.0]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.2.0
[0.1.0]: https://github.com/nlink-jp/voice-studio-mcp/releases/tag/v0.1.0
