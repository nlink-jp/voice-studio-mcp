// Package toolerr holds the stable error codes voice-studio-mcp's tools
// return, for a client to branch on. The error itself is nlink-jp/mcptool's
// (ADR-0017): {code, message, details}.
package toolerr

import "github.com/nlink-jp/mcptool"

const (
	CodeInvalidArguments   = mcptool.CodeInvalidArguments
	CodeMissingArgument    = mcptool.CodeMissingArgument
	CodeInvalidWorkspaceID = "invalid_workspace_id"
	CodePathNotAllowed     = "path_not_allowed"

	// Work directory, per organization ADR-021. Split out of path_not_allowed
	// so a caller can tell "you did not pass one" from "it is not there" from
	// "this server refuses to write there".
	CodeWorkDirRequired    = "work_dir_required"
	CodeWorkDirInvalid     = "work_dir_invalid"
	CodeWorkDirNotFound    = "work_dir_not_found"
	CodeWorkDirNotWritable = "work_dir_not_writable"
	CodeWorkDirDenied      = "work_dir_denied"
	CodeEngineUnavailable  = "engine_unavailable"
	CodeEngineRequest      = "engine_request_failed"
	CodeInvalidScript      = "invalid_script"
	CodeCastingUnresolved  = "casting_unresolved"
	CodeJobNotFound        = "job_not_found"
	CodeLineNotFound       = "line_not_found"
	CodeFFmpegFailed       = "ffmpeg_failed"
	CodeFFmpegNotFound     = "ffmpeg_not_found"
	CodeMasterIncomplete   = "master_incomplete"
	CodeWorkspaceFailed    = "workspace_failed"
	// The job manager refused a batch: too many are live, or the server is on
	// its way out (ADR-0017).
	CodeTooManyJobs  = "too_many_jobs"
	CodeShuttingDown = "shutting_down"
)
