package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nlink-jp/mcptool/job"
	"github.com/nlink-jp/mcptool/tooltest"
)

// ADR-030 §7: the real tools against the three probe clients, and ADR-021
// §10's schema contract (the tools that write under work_dir require it).
func TestTheProbesAndTheSchemaContract(t *testing.T) {
	h := newHarness(t)
	tooltest.ProbeMatrix(t, h.server)
	tooltest.SchemaContract(t, h.server(t), tooltest.Contract{PathTools: []string{"synthesize_line", "synthesize_script", "master"}})
}

// Every tool refuses an argument it does not declare, by name, and a
// declared name spelt in another case (encoding/json took it as the
// declared one before ADR-0017).
func TestEveryToolRefusesAnUndeclaredArgumentByName(t *testing.T) {
	h := newHarness(t)
	cl := openServer(t, h.server)
	for _, tool := range registeredTools(t) {
		for _, c := range []struct{ args, name string }{
			{`{"no_such_argument":1}`, "no_such_argument"},
			{`{"Work_dir":"/tmp"}`, "Work_dir"},
		} {
			te, ok := tooltest.ToolError(tooltest.Call(t, cl, tool.Name, c.args))
			if !ok || te.Code != "invalid_arguments" || te.Details["argument"] != c.name {
				t.Errorf("%s %s: %+v", tool.Name, c.args, te)
			}
		}
	}
}

// Refusals made before any synthesis, answered whole through the served
// tools.
func TestRefusalsAreAnsweredWhole(t *testing.T) {
	h := newHarness(t)
	id := h.seedWorkspace("ep1")
	q, _ := json.Marshal(h.root)
	for _, c := range []struct{ tool, args, want string }{
		{"check_job", `{}`, `{"code":"missing_argument","message":"missing required argument \"job_id\"","details":{"argument":"job_id"}}`},
		{"check_job", `{"job_id":" "}`, `{"code":"invalid_arguments","message":"job_id is required","details":{"argument":"job_id"}}`},
		{"check_job", `{"job_id":"job_x"}`, `{"code":"job_not_found","message":"job \"job_x\" not found — jobs do not survive a server restart; re-run synthesize_script (cached lines are skipped, so only missing lines are synthesized)"}`},
		{"master", `{"work_dir":` + string(q) + `,"workspace_id":"` + id + `","script_path":"s.jsonl","format":"wav"}`, `{"code":"invalid_arguments","message":"format must be mp3 or m4b, got \"wav\"","details":{"argument":"format"}}`},
		{"master", `{"work_dir":` + string(q) + `,"workspace_id":"` + id + `","script_path":"s.jsonl","output_name":"a/b"}`, `{"code":"invalid_arguments","message":"output_name must be a plain file name, got \"a/b\"","details":{"argument":"output_name"}}`},
		{"master", `{"work_dir":` + string(q) + `,"workspace_id":"` + id + `"}`, `{"code":"missing_argument","message":"missing required argument \"script_path\"","details":{"argument":"script_path"}}`},
	} {
		body, isErr := h.callTool(c.tool, json.RawMessage(c.args))
		if !isErr || string(body) != c.want {
			t.Errorf("%s %s:\n got %s\nwant %s", c.tool, c.args, body, c.want)
		}
	}
}

// check_job's answer, state by state, whole (migration policy §2.5): the
// old shape, a just-submitted batch reads running, failures are sorted and
// capped, and a batch the server stopped is cancelled with the old message
// (it was failed).
func TestCheckJobAnswersEachState(t *testing.T) {
	at := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	var many []Failure
	for i := 25; i > 0; i-- {
		many = append(many, Failure{LineID: i, Code: "engine_request_failed", Message: "m"})
	}
	for _, c := range []struct {
		snap job.Snapshot[Progress]
		want string
	}{
		{job.Snapshot[Progress]{ID: "j1", State: job.Queued, Progress: Progress{Total: 3, OutputDir: "/w/wav"}, QueuedAt: at},
			`{"job_id":"j1","state":"running","total":3,"done":0,"cached":0,"failed":0,"started_at":"2026-11-29T10:00:00Z","output_dir":"/w/wav"}`},
		{job.Snapshot[Progress]{ID: "j2", State: job.Done, Progress: Progress{Total: 3, Done: 2, Cached: 1, Failures: []Failure{{LineID: 3, Code: "engine_request_failed", Message: "x<y"}}, OutputDir: "/w/wav"}, QueuedAt: at, StartedAt: at, FinishedAt: at.Add(time.Minute)},
			`{"job_id":"j2","state":"done","total":3,"done":2,"cached":1,"failed":1,"failures":[{"line_id":3,"code":"engine_request_failed","message":"x<y"}],"started_at":"2026-11-29T10:00:00Z","finished_at":"2026-11-29T10:01:00Z","output_dir":"/w/wav"}`},
		{job.Snapshot[Progress]{ID: "j3", State: job.Cancelled, Progress: Progress{Total: 3, Done: 1, OutputDir: "/w/wav"}, Err: context.Canceled, QueuedAt: at, StartedAt: at, FinishedAt: at},
			`{"job_id":"j3","state":"cancelled","total":3,"done":1,"cached":0,"failed":0,"fatal_error":"server shut down while the job was running; re-run synthesize_script — cached lines are skipped automatically","started_at":"2026-11-29T10:00:00Z","finished_at":"2026-11-29T10:00:00Z","output_dir":"/w/wav"}`},
	} {
		var got strings.Builder
		enc := json.NewEncoder(&got)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(statusOf(c.snap))
		if strings.TrimSpace(got.String()) != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.snap.ID, got.String(), c.want)
		}
	}
	st := statusOf(job.Snapshot[Progress]{ID: "j4", State: job.Done, Progress: Progress{Total: 25, Failures: many}, QueuedAt: at})
	if st.Failed != 25 || len(st.Failures) != 20 || !st.FailuresTruncated || st.Failures[0].LineID != 6 || st.Failures[19].LineID != 25 {
		t.Errorf("capped failures: failed %d, %d listed, truncated %v, first %d", st.Failed, len(st.Failures), st.FailuresTruncated, st.Failures[0].LineID)
	}
	for err, want := range map[error]string{
		job.ErrTooMany: "too_many_jobs",
		job.ErrStopped: "shutting_down",
	} {
		if got, _ := json.Marshal(submitError(err)); !strings.Contains(string(got), `"code":"`+want+`"`) {
			t.Errorf("submitError(%v) = %s", err, got)
		}
	}
}

// The lines of every batch share the [synthesis] concurrency slots, as
// before; a batch the server stops lets its started lines finish and ends
// cancelled — it was recorded as failed before.
func TestBatchesShareTheLineSlotsAndAStoppedBatchIsCancelled(t *testing.T) {
	jobs := NewJobs(1, nil)
	var running, peak atomic.Int32
	release := make(chan struct{})
	line := func(ctx context.Context) (bool, error) {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		defer running.Add(-1)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return false, nil
	}
	a, err := jobs.SubmitBatch("/w", []Item{{LineID: 1, Run: line}, {LineID: 2, Run: line}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := jobs.SubmitBatch("/w", []Item{{LineID: 3, Run: line}})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if p := peak.Load(); p != 1 {
		t.Errorf("%d lines ran at once with one slot", p)
	}
	jobs.Stop()
	close(release)
	if !jobs.Wait(5 * time.Second) {
		t.Fatal("the stopped batches did not unwind")
	}
	for _, id := range []string{a, b} {
		if s, _ := jobs.Get(id); s.State != job.Cancelled {
			t.Errorf("%s: %s, want cancelled", id, s.State)
		}
	}
}

// Every code toolerr declares is in usage.md's recovery table, read from the
// source, and so is mcptool's internal_error.
func TestUsageNamesEveryDeclaredCode(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "../toolerr/toolerr.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	fromMCPTool := map[string]string{"CodeInvalidArguments": "invalid_arguments", "CodeMissingArgument": "missing_argument"}
	n := 0
	for _, d := range file.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, spec := range g.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "Code") || i >= len(vs.Values) {
					continue
				}
				var code string
				switch v := vs.Values[i].(type) {
				case *ast.BasicLit:
					code, _ = strconv.Unquote(v.Value)
				case *ast.SelectorExpr:
					code = fromMCPTool[v.Sel.Name]
				}
				if code == "" {
					t.Fatalf("%s: a value this test cannot read", name.Name)
				}
				n++
				if !strings.Contains(usageMarkdown, "| "+code+" |") {
					t.Errorf("usage.md's recovery table has no row for %s", code)
				}
			}
		}
	}
	if n < 20 {
		t.Fatalf("read %d codes; the test is watching too little", n)
	}
	if !strings.Contains(usageMarkdown, "| internal_error |") {
		t.Error("usage.md's recovery table has no row for mcptool's internal_error")
	}
}

// A line's panic is that line's failure, internal_error, and the batch goes
// on: each line has a goroutine of its own, out of mcptool's recover, where
// a panic ended the process before.
func TestALinePanicIsThatLinesFailure(t *testing.T) {
	var log syncBuffer
	jobs := NewJobs(2, slog.New(slog.NewTextHandler(&log, nil)))
	id, err := jobs.SubmitBatch("/w", []Item{
		{LineID: 1, Run: func(context.Context) (bool, error) { panic(strings.Repeat("x", 1000)) }},
		{LineID: 2, Run: func(context.Context) (bool, error) { return true, nil }},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := waitFinished(t, jobs, id)
	st := statusOf(s)
	if st.State != "done" || st.Done != 1 || st.Cached != 1 || st.Failed != 1 {
		t.Fatalf("status = %+v", st)
	}
	if f := st.Failures[0]; f.LineID != 1 || f.Code != "internal_error" || !strings.Contains(f.Message, "panic: ") || len(f.Message) > 300 {
		t.Errorf("failure = %+v (%d bytes)", f, len(f.Message))
	}
	if out := log.String(); !strings.Contains(out, "a line panicked") || !strings.Contains(out, "stack=") {
		t.Errorf("the panic's stack is not in the log: %s", out)
	}
}

// syncBuffer is a bytes.Buffer a logger may write from several goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A stopped batch's Wait waits for the line still in flight, and a line that
// was waiting for a slot is never started. (The waiting batch is parked in its
// select when the stop comes, so it wakes on the stop; the case where the stop
// and a free slot are both ready as it enters the select — select then picks
// either — cannot be arranged from outside, and is held by the ctx check right
// after the slot is taken in SubmitBatch.)
func TestAStoppedBatchWaitsForItsLineAndStartsNoOther(t *testing.T) {
	for range 5 {
		jobs := NewJobs(1, nil)
		release, started := make(chan struct{}), make(chan struct{})
		var second atomic.Bool
		if _, err := jobs.SubmitBatch("/w", []Item{{LineID: 1, Run: func(context.Context) (bool, error) {
			close(started)
			<-release // ignores the stop: a write in flight
			return false, nil
		}}}); err != nil {
			t.Fatal(err)
		}
		<-started // the one slot is taken before the second batch asks for it
		b, err := jobs.SubmitBatch("/w", []Item{{LineID: 2, Run: func(context.Context) (bool, error) {
			second.Store(true)
			return false, nil
		}}})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
		jobs.Stop()
		if jobs.Wait(20 * time.Millisecond) {
			t.Fatal("Wait returned with a line still in flight")
		}
		close(release)
		if !jobs.Wait(5 * time.Second) {
			t.Fatal("the stopped batches did not unwind")
		}
		if second.Load() {
			t.Fatal("a line waiting for its slot started after the stop")
		}
		if s, _ := jobs.Get(b); s.State != job.Cancelled {
			t.Errorf("waiting batch: %s, want cancelled", s.State)
		}
	}
}

// waitFinished polls a batch until it has finished.
func waitFinished(t *testing.T, jobs *Jobs, id string) job.Snapshot[Progress] {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s, ok := jobs.Get(id); ok && !s.FinishedAt.IsZero() {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("batch %s did not finish", id)
	return job.Snapshot[Progress]{}
}
