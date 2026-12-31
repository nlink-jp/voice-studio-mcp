# voice-studio-mcp

> Local, multi-speaker **Japanese** speech synthesis for AI agents — turn a
> multi-voice script into mastered audio (radio drama, audiobook, podcast,
> panel, briefing, …). Single-binary MCP server, AivisSpeech Engine backend.
>
> **Language: Japanese only.** The AivisSpeech Engine synthesizes Japanese;
> other languages are not supported.

## Why this exists

Producing scripted, multi-voice spoken audio takes two kinds of work: the
*intellectual* part (script conversion, speaker attribution, performance
direction) and the *mechanical* part (speech synthesis, retakes,
mastering). AI agents such as Claude Code and Cowork handle the first
part well — but they have no voice. voice-studio-mcp gives them one:
a fully local MCP server that wraps
[AivisSpeech Engine](https://github.com/Aivis-Project/AivisSpeech-Engine)
(VOICEVOX-compatible API, Style-Bert-VITS2-family models) and turns an
agent-authored script into mastered audio. Radio drama and audiobooks were
its first use cases; the bundled multi-actor-narration skill adds podcasts,
panels, news briefings, and lessons. No cloud APIs, no credentials.

The engine's voice models are **Japanese**, so voice-studio-mcp produces
Japanese audio only — other languages are out of scope.

## Features

- **Speaker catalog with license metadata** — author-declared license text
  is collected automatically from each model's AIVM manifest (`declared`),
  and human-reviewed config entries mark models `verified`; the `licenses`
  subcommand turns declarations into reviewable config skeletons.
- **Pronunciation dictionaries** — register proper-noun readings per work
  so character names are never misread.
- **Batch synthesis with a content-hash cache** — edit three lines of a
  200-line script and only those three lines are re-synthesized.
- **Async jobs** — long scripts synthesize in the background; poll with
  `check_job` while `state` is `running` (then `done`, with any failed lines
  listed, `cancelled` if the server shut down, or `failed` if the server hit
  a bug). At most 128 run at once.
- **Mastering** — ffmpeg concat with per-line pauses, one-pass loudness
  normalization (-18 LUFS default; configurable), mp3 or m4b with scene
  chapters, and an auto-generated credits file.
- **Engine lifecycle management** — spawns the AivisSpeech Engine on
  startup and reaps it on shutdown (or attaches to one that is already
  running).
- **Both eras of the MCP protocol** — the 2026-07-28 revision (clients that
  probe with `server/discover`) and the earlier `initialize` handshake
  (2025-11-25, 2025-06-18, 2024-11-05), through the organization's module
  [nlink-jp/mcp](https://github.com/nlink-jp/mcp). A `master` the client
  cancels places nothing; requests piped in are all answered before the
  server exits at end of input.
  ([ADR-0016](docs/en/adr/0016-mcp-through-nlink-jp-mcp.md))
- **The organization's tool conventions** — through
  [nlink-jp/mcptool](https://github.com/nlink-jp/mcptool): every tool refuses
  an argument it does not declare (names match exactly, case included), a
  wrong type, or a required argument left out before it runs, and names the
  argument in `details.argument` (`missing_argument` when left out,
  `invalid_arguments` when empty or malformed).
  ([ADR-0017](docs/en/adr/0017-tool-conventions-through-mcptool.md))

## Requirements

- **Japanese-language content only** — the engine's voice models are Japanese; non-Japanese text is not supported
- macOS on Apple Silicon (v1 target)
- [AivisSpeech](https://aivis-project.com/) installed (bundles the engine)
- `ffmpeg` in PATH (only for the `master` tool): `brew install ffmpeg`
- Go 1.27.5+ (only when building from source)

## Quick start

```sh
make build                     # → dist/voice-studio-mcp
dist/voice-studio-mcp doctor   # verify engine / ffmpeg / config
```

Register with an MCP client (e.g. Claude Code):

```json
{
  "mcpServers": {
    "voice-studio": {
      "command": "/path/to/dist/voice-studio-mcp",
      "args": ["serve"]
    }
  }
}
```

Configuration lives at `~/.config/voice-studio-mcp/config.toml`
(see [config.example.toml](config.example.toml)); everything has
sensible defaults.

## Subcommands

| Command | Description |
|---------|-------------|
| `serve` | Start the MCP stdio server (default when no subcommand is given) |
| `doctor` | Diagnose the environment (config, engine, ffmpeg, workspace dir). `--fix` repairs an unsigned AivisSpeech Engine macOS refuses to launch (ADR-0012) |
| `licenses` | Collect voice-model license declarations for review (`--full <uuid>` full text, `--toml` config skeleton) |
| `version` | Print the version (`--version` prints the same string) |

## Troubleshooting: the engine won't start

Run `voice-studio-mcp doctor` first — it reports the engine, ffmpeg, and
config state read-only, so it will point at the specific problem.

**"The engine exits immediately / macOS won't let it launch / it's killed
on spawn."** This is the most common report. AivisSpeech ships as an
**unsigned, un-notarized** bundle whose nested libraries carry mismatched
code signatures; modern macOS kills it at load time, and removing the
quarantine flag alone is not enough on some machines. Fix it in one step:

```sh
voice-studio-mcp doctor        # shows NG/warn engine signature if affected
voice-studio-mcp doctor --fix  # strips quarantine + ad-hoc re-signs the engine
```

`--fix` only touches the engine subtree (never the wider app) and is
idempotent. **Re-run it after every AivisSpeech update** (an update
restores the quarantine flag). macOS only; see
[ADR-0012](docs/en/adr/0012-engine-signature-self-repair.md) for why this
is a local repair rather than a re-signed engine fork.

**"initialize hangs for a long time on first use."** The first model load
takes minutes. Raise `engine.startup_timeout_seconds`, or launch the
AivisSpeech GUI once to finish model setup (the server then attaches to it).

**"engine command not found."** AivisSpeech isn't installed, or it's in a
non-standard location — set `engine.command` in the config.

The full symptom→remedy table is in the
[setup guide](docs/en/reference/setup.md#7-troubleshooting).

## Tools

| Tool | Description |
|------|-------------|
| `get_usage` | This server's operating manual (workspace model, schema, recovery table) — call it first from clients without the bundled skill |
| `list_speakers` | Installed voice models + styles + license metadata |
| `register_dictionary` | Register work-specific pronunciations (katakana readings, accent) |
| `synthesize_script` | Batch-synthesize a script JSONL → `wav/<id>.wav` (async; returns `job_id`) |
| `synthesize_line` | Synchronous single-line synthesis (retakes, voice auditioning via `style_id`) |
| `check_job` | Progress and per-line failures of a batch job |
| `master` | Concat + loudnorm + mp3/m4b (+ chapters) + credits file |

Tool results are compact JSON summaries (paths, counts, durations) —
audio bytes are never returned to the client.

## Claude Code skill (bundled)

The repository bundles the **multi-actor-narration** skill — the operational
form of the agent workflow (input → casting → dictionary → synthesis →
retakes → mastering, with mandatory human checkpoints). One skill routes to
five formats over the same voice-studio pipeline:

- **talk-podcast / panel-discussion / news-briefing / lesson-narration** —
  document or theme → multi-speaker explainer audio
- **audio-drama** — novel / script → narrated audio drama / audiobook
  (the generalized successor of the former radio-drama skill)

### Installing the skill

The server and the skill install separately: Homebrew and the binary zip carry
the server only. Every release attaches the skill as its own asset,
`multi-actor-narration-vX.Y.Z.zip`, whose root is the skill folder. Take the
one from the release that matches your server — an older skill teaches
arguments the server no longer accepts.

- **Claude (desktop app / claude.ai)** — Customize → Skills → upload the zip.
  Upload the new zip again after each update; the app keeps the old one until
  you do.
- **Claude Code** — unpack it into `~/.claude/skills/`:
  `unzip multi-actor-narration-vX.Y.Z.zip -d ~/.claude/skills/`
- **gem-agent / lagent** — unpack it into the runtime's own skill directory,
  `~/.config/gem-agent/skills/` or `~/.config/lagent/skills/`. Copy, do not
  link: their sandboxes cannot read `~/.claude`, so a link to an install there
  does not load.

From a clone, `make install-skill` builds the zip and unpacks it into
`~/.claude/skills/` (`SKILLS_DEST=<dir>` for another directory), and
`make package-skill` only builds `dist/multi-actor-narration-<version>.zip`.

Then ask the agent:
*"/multi-actor-narration samples/manuscript.ja.md"* (routes to audio-drama),
or point it at a PDF/theme for an explainer format. The skill ships here, not
in a separate repo, so it always matches this server's schema and tools:
`internal/tools/skill_test.go` holds it to the server in both directions —
every tool is named, every identifier the skill writes in backticks (a snake_case name, or the key of a `key: value` example) exists in the server, retired names stay absent, and the templates and
script examples parse with the server's own parsers — and
`make test` runs the organization's skill validator (ADR-0009, ADR-0015). A
one-word name in backticks cannot be told from an ordinary word and is not
checked.

### Script JSONL (canonical schema)

One utterance per line; the schema is the contract for agent-side skills:

```jsonl
{"id":1,"scene":1,"speaker":"narrator","text":"夜のとばりが街を包んでいた。","pause_after_ms":800}
{"id":2,"scene":1,"speaker":"美咲","text":"……本当に、行くの?","style":"悲しみ","intensity":1.4,"speed":0.9}
```

- `id` (required, unique, >0) — output is `wav/<id>.wav`; retakes overwrite
- `speaker` (required) — resolved via the casting table
- `style` / `intensity` (0–2) / `speed` (0.5–2) / `volume` (0–2) —
  performance direction (`volume` sets relative balance; overall loudness
  is governed by the mastering `loudnorm_i` target)
- `pause_after_ms` — silence inserted at mastering time (does not
  invalidate the synthesis cache)
- `scene` — m4b chapter boundaries

### Casting table (`casting.toml` in the workspace root)

```toml
[characters."narrator"]
speaker_uuid = "..."          # from list_speakers
style_id = 888753760          # default style
credit = "AivisSpeech:Anneli"
license_checked = true        # human confirmed the model's terms

[characters."美咲"]
speaker_uuid = "..."
style_id = 933744512

[characters."美咲".styles]    # script line "style" → style id
"悲しみ" = 933744513
```

### Typical agent flow

1. `list_speakers` → cast characters, write `casting.toml`
2. `register_dictionary` → proper-noun readings
3. Write the script JSONL into `<workspace>/script/`
4. `synthesize_script` → poll `check_job`
5. `synthesize_line` for retakes
6. `master` → mp3/m4b + credits

## Workspace layout

Every workspace tool accepts an optional `work_dir` — the absolute
path of a directory the agent prepared in its own writable area (e.g.
inside the project directory). This is how sandboxed MCP clients whose
writes are restricted to the project tree use the server; the server never
follows symlinks out of a workspace (kernel-enforced via os.Root,
ADR-0010), and the workspace directory itself must be a real directory — if
`<work_dir>/<workspace_id>` is a symlink, the call is refused and names what
the id resolved to, instead of running against the link's target. It is
required and has no default — a directory the server picked
is one you may not be able to open.

A `work_dir` naming a system location, your home directory itself, a
credential or agent-control location (`~/.ssh`, `~/.aws`, `~/.claude`, …) or
**this server's own config directory (`~/.config/voice-studio-mcp`)** is
refused with `work_dir_denied`, subdirectories included, under any spelling
([nlink-jp/pathguard](https://github.com/nlink-jp/pathguard) makes that
judgement). The work directory is yours; ours is not a workspace.

Every file the server reads from a workspace — the script, the casting table,
the line WAVs `master` joins — is judged first: one that is a `.env`, lies in
this server's config directory, or is where a link directly inside a
credential directory points is refused with `path_not_allowed` (a refused WAV
counts as missing) before anything reads it — whether or not the file is
there, with the same answer either way. A workspace can contain such a place
(one inside a sync folder that `~/.ssh/config` links into), and read as a
script its contents would come back in a parse error. Two spellings still get
past it — a name in another Unicode normalisation and a hard link; the limits
are listed in [ADR-0014](docs/en/adr/0014-pathguard.md).

```
<work_dir>/<workspace_id>/
├── script/          script JSONL files (agent-authored)
├── casting.toml     character → voice mapping
├── dict/words.json  registered dictionary record
├── wav/<id>.wav     per-line synthesized audio
├── cache/index.json synthesis cache index
└── master/          mastered outputs + credits
```

## Testing

```sh
make test        # unit tests (no AivisSpeech / ffmpeg required)
make test-e2e    # build + drive the binary over stdio against a mock engine
VOICE_STUDIO_TEST_REAL_ENGINE=1 make test-e2e   # opt-in: real engine
```

## License notes

The server code is MIT. **Voice models have their own terms**, separate
from any software license. The review workflow (ADR-0008):

1. `voice-studio-mcp licenses` — see what each installed model declares
2. `voice-studio-mcp licenses --full <speaker_uuid>` — read the full terms
3. `voice-studio-mcp licenses --toml` — generate `[[speaker_metadata]]`
   skeletons; fill `license_url` / `commercial_use` and delete the REVIEW
   note once accepted
4. Set `license_checked = true` in `casting.toml` per work, and ship the
   generated credits file with your production

`list_speakers` reports `verified` (human-reviewed) / `declared` (manifest
text present, unreviewed) / `unverified`; only `verified` models belong in
published audio.

The registry is **user data**: it lives in your user config, reflects the
models installed on *your* machine and *your* review, and must not be
committed to shared repositories. Since speaker_uuid is model-intrinsic
(not machine-local), you may sync it across your own machines via personal
dotfiles.

## Documentation

- [`docs/en/reference/agent-workflow.md`](docs/en/reference/agent-workflow.md) — the agent workflow guide (hand this to Claude Code / Cowork; sample material in [`samples/`](samples/))
- [`docs/en/reference/setup.md`](docs/en/reference/setup.md) — setup guide (install → first production → troubleshooting)
- [`docs/en/reference/architecture.md`](docs/en/reference/architecture.md) — architecture overview and decision index
- [`docs/en/adr/`](docs/en/adr/) — the ADRs recording the *why* behind non-obvious designs
- [`docs/en/voice-studio-mcp-rfp.md`](docs/en/voice-studio-mcp-rfp.md) — the original RFP
- 日本語版: [`docs/ja/`](docs/ja/) (セットアップ / アーキテクチャ / ADR / RFP)

## License

MIT — see [LICENSE](LICENSE).
