package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/voice-studio-mcp/internal/master"
	"github.com/nlink-jp/voice-studio-mcp/internal/toolerr"
)

// masterArgs are the tool's arguments; their names are its schema's.
type masterArgs struct {
	WorkspaceID string `json:"workspace_id"`
	WorkDir     string `json:"work_dir"`
	ScriptPath  string `json:"script_path"`
	CastingPath string `json:"casting_path"`
	Format      string `json:"format"`
	OutputName  string `json:"output_name"`
	Chapters    *bool  `json:"chapters"`
}

func registerMaster(ms *mcptool.Server, d *Deps) error {
	return mcptool.Add(ms, mcptool.Tool{
		Name: "master",
		Description: "Concatenate the synthesized line WAVs of a script (in script order, inserting each line's " +
			"pause_after_ms as silence), normalize loudness, and encode to mp3 or m4b (audiobook with scene " +
			"chapters). Also writes a credits file from the casting table and reports characters whose voice-model " +
			"license was never verified. Fails with master_incomplete if any line has not been synthesized yet.",
		InputSchema: json.RawMessage(`{
  "type": "object",
  "required": ["work_dir", "workspace_id", "script_path"],
  "properties": {
    "workspace_id": {"type": "string"},
    "work_dir": {"type": "string", "description": "Absolute path to a directory you can read back \u2014 your session or working directory. The workspace is <work_dir>/<workspace_id>/ and every file this server writes lands under it, so a directory you cannot open leaves you holding a path to nothing. It must already exist, and nothing here expands ~ or resolves a relative path."},
    "script_path": {"type": "string", "description": "Script JSONL path relative to the workspace root"},
    "casting_path": {"type": "string", "description": "Casting table path relative to the workspace root (default casting.toml)"},
    "format": {"type": "string", "enum": ["mp3", "m4b"], "description": "Output format (default mp3)"},
    "output_name": {"type": "string", "description": "Output basename without extension (default: script file name)"},
    "chapters": {"type": "boolean", "description": "m4b only: emit scene-boundary chapters (default true)"}
  },
  "additionalProperties": false
}`),
	}, d.master)
}

func (d *Deps) master(ctx context.Context, in masterArgs) (any, error) {
	if in.Format == "" {
		in.Format = "mp3"
	}
	if in.Format != "mp3" && in.Format != "m4b" {
		return nil, mcptool.Errorf(toolerr.CodeInvalidArguments, "format must be mp3 or m4b, got %q", in.Format).With("argument", "format")
	}
	chapters := true
	if in.Chapters != nil {
		chapters = *in.Chapters
	}
	if in.OutputName != "" && (strings.ContainsAny(in.OutputName, "/\\") || strings.Contains(in.OutputName, "..")) {
		return nil, mcptool.Errorf(toolerr.CodeInvalidArguments, "output_name must be a plain file name, got %q", in.OutputName).With("argument", "output_name")
	}

	workDir, err := d.WorkDir.Resolve(ctx, in.WorkDir)
	if err != nil {
		return nil, err
	}
	ws, err := d.WS.EnsureUnder(workDir, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	lines, casting, err := loadValidatedScript(ws, in.ScriptPath, in.CastingPath)
	if err != nil {
		return nil, err
	}

	stem := strings.TrimSuffix(filepath.Base(in.ScriptPath), filepath.Ext(in.ScriptPath))
	m := &master.Master{Runner: d.Runner, Cfg: d.Cfg.Master}
	return m.Build(ctx, ws, stem, lines, casting, master.Options{
		Format:     in.Format,
		OutputName: in.OutputName,
		Chapters:   chapters,
	})
}
