// Package tools implements the MCP tools exposed by voice-studio-mcp.
//
// Every tool returns a compact JSON summary (paths, counts, durations) —
// never audio bytes — to keep token cost low for LLM clients.
package tools

import (
	"log/slog"

	"github.com/nlink-jp/mcptool"
	"github.com/nlink-jp/mcptool/workdir"

	"github.com/nlink-jp/voice-studio-mcp/internal/config"
	"github.com/nlink-jp/voice-studio-mcp/internal/engine"
	"github.com/nlink-jp/voice-studio-mcp/internal/master"
	"github.com/nlink-jp/voice-studio-mcp/internal/synth"
	"github.com/nlink-jp/voice-studio-mcp/internal/workspace"
)

// Deps carries the shared dependencies of all tools.
type Deps struct {
	Cfg    *config.Config
	Client *engine.Client
	Synth  *synth.Synthesizer
	WS     *workspace.Manager
	// WorkDir resolves and validates the per-call work directory: the
	// argument, then the request's _meta, then an error (organization
	// ADR-021). Build it with workdir.New (mcptool); the zero value refuses
	// every call.
	WorkDir workdir.Resolver
	// Jobs runs synthesize_script batches under the job manager's own ctx,
	// not the call's: a batch outlives the call that started it, and stops
	// when the server does (serve.Run stops it).
	Jobs *Jobs
	// Runner executes ffmpeg for the master tool (fake in tests).
	Runner master.Runner
	Logger *slog.Logger
}

// Register attaches all tools to the MCP server.
func Register(ms *mcptool.Server, d *Deps) error {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Jobs == nil {
		d.Jobs = NewJobs(d.Cfg.Synthesis.Concurrency, d.Logger)
	}
	if d.Runner == nil {
		d.Runner = master.ExecRunner{}
	}
	for _, r := range []func(*mcptool.Server, *Deps) error{
		registerGetUsage, registerListSpeakers, registerRegisterDictionary,
		registerSynthesizeLine, registerSynthesizeScript, registerCheckJob, registerMaster,
	} {
		if err := r(ms, d); err != nil {
			return err
		}
	}
	return nil
}
