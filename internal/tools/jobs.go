package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"runtime/debug"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nlink-jp/mcptool"
	"github.com/nlink-jp/mcptool/job"

	"github.com/nlink-jp/voice-studio-mcp/internal/toolerr"
)

// maxReportedFailures bounds the failures attached to one status response.
const maxReportedFailures = 20

// Failure describes one failed line.
type Failure struct {
	LineID  int    `json:"line_id"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Item is one unit of a batch: a line id plus the closure that renders it.
type Item struct {
	LineID int
	// Run synthesizes the line and reports whether it was a cache hit.
	Run func(ctx context.Context) (cached bool, err error)
}

// Progress is a batch job's running count, reported as each line ends.
type Progress struct {
	Total     int
	Done      int
	Cached    int
	Failures  []Failure
	OutputDir string
}

// Jobs runs synthesize_script batches on mcptool's job manager: every batch
// starts at once, as it always did (no queue), up to 128 live batches, and
// the lines of all of them share one semaphore of [synthesis] concurrency
// slots, as before (ADR-0017).
type Jobs struct {
	*job.Manager[Progress]
	sem    chan struct{}
	logger *slog.Logger
}

// NewJobs builds the batch manager with concurrency line slots (minimum 1);
// a panic — a batch's or a line's — goes to logger with its stack.
func NewJobs(concurrency int, logger *slog.Logger) *Jobs {
	if concurrency < 1 {
		concurrency = 1
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Jobs{
		Manager: job.New[Progress](job.Options{Unbounded: true, Logger: logger}),
		sem:     make(chan struct{}, concurrency),
		logger:  logger,
	}
}

// maxPanicBytes bounds a panic's value in a line's failure, as mcptool bounds
// a batch's: up to 20 failures ride on every check_job answer.
const maxPanicBytes = 128

// clipPanic cuts s to maxPanicBytes on a rune boundary.
func clipPanic(s string) string {
	if len(s) <= maxPanicBytes {
		return s
	}
	cut := maxPanicBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// runLine runs one line and turns its panic into the line's failure: each
// line has a goroutine of its own, which mcptool's recover around the batch
// does not reach, so a panic there would end the process (ADR-0017).
func (j *Jobs) runLine(ctx context.Context, it Item) (cached bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			j.logger.Error("synthesize_script: a line panicked", "line_id", it.LineID, "panic", r, "stack", string(debug.Stack()))
			cached, err = false, mcptool.Errorf(mcptool.CodeInternal, "the server hit a bug synthesizing this line: panic: %s", clipPanic(fmt.Sprint(r)))
		}
	}()
	return it.Run(ctx)
}

// SubmitBatch starts a batch over items and returns its id at once. A line
// that fails is recorded and the batch goes on; the batch ends done. When
// the server stops it, the lines already started finish (each writes
// atomically) and the batch ends cancelled.
func (j *Jobs) SubmitBatch(outputDir string, items []Item) (string, error) {
	initial := Progress{Total: len(items), OutputDir: outputDir}
	return j.Submit("synthesize_script", initial, func(ctx context.Context, report func(Progress)) (any, error) {
		var mu sync.Mutex
		p := initial
		record := func(lineID int, cached bool, err error) {
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				f := Failure{LineID: lineID, Code: "error", Message: err.Error()}
				var te *mcptool.Error
				if errors.As(err, &te) {
					f.Code, f.Message = te.Code, te.Message
				}
				p.Failures = append(p.Failures, f)
			} else {
				p.Done++
				if cached {
					p.Cached++
				}
			}
			snap := p
			snap.Failures = append([]Failure(nil), p.Failures...)
			report(snap)
		}
		var wg sync.WaitGroup
		for _, it := range items {
			select {
			case <-ctx.Done():
				wg.Wait()
				return nil, ctx.Err()
			case j.sem <- struct{}{}:
			}
			// select picks at random when the stop and a free slot are both
			// ready: a line that took its slot after the stop is not started.
			if ctx.Err() != nil {
				<-j.sem
				wg.Wait()
				return nil, ctx.Err()
			}
			wg.Add(1)
			go func(it Item) {
				defer wg.Done()
				defer func() { <-j.sem }()
				cached, err := j.runLine(ctx, it)
				record(it.LineID, cached, err)
			}(it)
		}
		wg.Wait()
		// A batch the server stopped returns the cancellation, so it is
		// recorded as cancelled — it was recorded as failed before.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, nil
	})
}

// Status is check_job's answer: the shape it had before mcptool/job, with
// the state spelled as mcptool spells it (ADR-0017).
type Status struct {
	JobID             string    `json:"job_id"`
	State             string    `json:"state"` // running | done | failed | cancelled
	Total             int       `json:"total"`
	Done              int       `json:"done"`
	Cached            int       `json:"cached"`
	Failed            int       `json:"failed"`
	Failures          []Failure `json:"failures,omitempty"`
	FailuresTruncated bool      `json:"failures_truncated,omitempty"`
	FatalError        string    `json:"fatal_error,omitempty"`
	StartedAt         string    `json:"started_at"`
	FinishedAt        string    `json:"finished_at,omitempty"`
	OutputDir         string    `json:"output_dir"`
}

// cancelledMessage is what a batch the server stopped says.
const cancelledMessage = "server shut down while the job was running; re-run synthesize_script — cached lines are skipped automatically"

// statusOf turns a batch's snapshot into check_job's answer.
func statusOf(s job.Snapshot[Progress]) Status {
	st := Status{
		JobID:     s.ID,
		State:     string(s.State),
		Total:     s.Progress.Total,
		Done:      s.Progress.Done,
		Cached:    s.Progress.Cached,
		Failed:    len(s.Progress.Failures),
		OutputDir: s.Progress.OutputDir,
		StartedAt: s.QueuedAt.Format(time.RFC3339),
	}
	if !s.StartedAt.IsZero() {
		st.StartedAt = s.StartedAt.Format(time.RFC3339)
	}
	if !s.FinishedAt.IsZero() {
		st.FinishedAt = s.FinishedAt.Format(time.RFC3339)
	}
	failures := s.Progress.Failures
	if len(failures) > maxReportedFailures {
		failures = failures[:maxReportedFailures]
		st.FailuresTruncated = true
	}
	st.Failures = append([]Failure(nil), failures...)
	sort.Slice(st.Failures, func(i, j int) bool { return st.Failures[i].LineID < st.Failures[j].LineID })
	// A batch starts at once (Unbounded); the instant between Submit and its
	// goroutine starting reads as running, as it always did.
	if s.State == job.Queued {
		st.State = string(job.Running)
	}
	switch s.State {
	case job.Cancelled:
		st.FatalError = cancelledMessage
	case job.Failed:
		st.FatalError = s.Err.Error()
	}
	return st
}

// submitError says why the job manager refused a batch.
func submitError(err error) error {
	switch {
	case errors.Is(err, job.ErrTooMany):
		return mcptool.NewError(toolerr.CodeTooManyJobs,
			"too many synthesize_script jobs are running (128); wait for some to finish (check_job) and submit again")
	case errors.Is(err, job.ErrStopped):
		return mcptool.NewError(toolerr.CodeShuttingDown, "the server is shutting down and takes no new synthesis job")
	}
	return err
}
