package tools

import (
	"context"
	"encoding/json"
	"github.com/nlink-jp/mcptool"
	"strings"

	"github.com/nlink-jp/voice-studio-mcp/internal/toolerr"
)

// checkJobArgs are the tool's arguments; their names are its schema's.
type checkJobArgs struct {
	JobID string `json:"job_id"`
}

func registerCheckJob(ms *mcptool.Server, d *Deps) error {
	return mcptool.Add(ms, mcptool.Tool{
		Name: "check_job",
		Description: "Check the progress of a synthesize_script job: state (running/done/cancelled/failed), line counts, " +
			"and per-line failures. Jobs do not survive a server restart — if the job_id is unknown, re-run " +
			"synthesize_script (the cache makes that cheap).",
		InputSchema: json.RawMessage(`{
  "type": "object",
  "required": ["job_id"],
  "properties": {
    "job_id": {"type": "string"}
  },
  "additionalProperties": false
}`),
	}, d.checkJob)
}

func (d *Deps) checkJob(_ context.Context, in checkJobArgs) (any, error) {
	if strings.TrimSpace(in.JobID) == "" {
		return nil, mcptool.NewError(toolerr.CodeInvalidArguments, "job_id is required").With("argument", "job_id")
	}
	snap, ok := d.Jobs.Get(in.JobID)
	if !ok {
		return nil, mcptool.Errorf(toolerr.CodeJobNotFound,
			"job %q not found — jobs do not survive a server restart; re-run synthesize_script (cached lines are skipped, so only missing lines are synthesized)", in.JobID)
	}
	return statusOf(snap), nil
}
