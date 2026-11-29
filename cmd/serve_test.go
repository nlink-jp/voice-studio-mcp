package cmd

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/mcp"
	"github.com/nlink-jp/mcp/client"
	"github.com/nlink-jp/mcptool/serve"

	"github.com/nlink-jp/voice-studio-mcp/internal/engine/enginetest"
	"github.com/nlink-jp/voice-studio-mcp/internal/tools"
)

// withConfig points serve at a config file of its own whose engine is a mock
// the server attaches to (mode "external"), so the developer's config and
// engine never reach the test.
func withConfig(t *testing.T) {
	t.Helper()
	mock := enginetest.New()
	t.Cleanup(mock.Close)
	cfgFile := filepath.Join(t.TempDir(), "config.toml")
	body := "[engine]\nmode = \"external\"\nurl = \"" + mock.URL() + "\"\n"
	if err := os.WriteFile(cfgFile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	orig := configPath
	configPath = cfgFile
	t.Cleanup(func() { configPath = orig })
}

// withStreams hands serve the given stdin and stdout.
func withStreams(t *testing.T, in io.Reader, out io.Writer) {
	t.Helper()
	origIn, origOut := serveStdin, serveStdout
	serveStdin, serveStdout = in, out
	t.Cleanup(func() { serveStdin, serveStdout = origIn, origOut })
}

// SIGINT and SIGTERM end the server through its ctx, even while stdin is
// open (server-migration §2), and both are the ones registered.
func TestASignalEndsTheServer(t *testing.T) {
	withConfig(t)
	orig := serve.NotifyContext
	t.Cleanup(func() { serve.NotifyContext = orig })
	var registered []os.Signal
	serve.NotifyContext = func(parent context.Context, sigs ...os.Signal) (context.Context, context.CancelFunc) {
		registered = sigs
		ctx, cancel := context.WithCancel(parent)
		go func() { time.Sleep(100 * time.Millisecond); cancel() }() // the signal arrives
		return ctx, cancel
	}
	inR, inW := io.Pipe()
	defer func() { _ = inW.Close() }()
	withStreams(t, inR, io.Discard)
	done := make(chan error, 1)
	go func() { done <- runServe(nil, nil) }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("runServe: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not end on the signal")
	}
	for _, want := range []os.Signal{syscall.SIGINT, syscall.SIGTERM} {
		if !slices.Contains(registered, want) {
			t.Errorf("%v is not among the signals that end the server: %v", want, registered)
		}
	}
}

// What serve runs opens with nlink-jp/mcp's client in the modern era, lists
// its seven tools with the instructions, and returns nil once stdin ends.
func TestServeOpensWithTheModuleClient(t *testing.T) {
	withConfig(t)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	withStreams(t, inR, outW)
	done := make(chan error, 1)
	go func() {
		done <- runServe(nil, nil)
		_ = outW.Close()
	}()
	conn, err := client.NewLineConn(outR, inW, func() { _ = inW.Close() }, client.LineOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl, err := client.Open(ctx, conn, client.Options{Client: mcp.Implementation{Name: "test", Version: "0"}})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if cl.Era() != mcp.EraModern || cl.Server().Name != "voice-studio-mcp" || cl.Instructions() != tools.Instructions {
		t.Errorf("era %v, server %+v, instructions %q", cl.Era(), cl.Server(), cl.Instructions())
	}
	list, err := cl.ListTools(ctx)
	if err != nil || len(list.Tools) != 7 {
		t.Fatalf("tools/list = %+v, %v", list, err)
	}
	_ = cl.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("runServe after EOF: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not end when stdin closed")
	}
	_ = outR.Close()
}

// On its way out serve.Run stops the batch jobs and waits up to 30 s for
// the lines in flight, before the deferred engine stop: the jobs are the
// background work, and the bound is jobDrain.
func TestServeStopsAndDrainsTheJobs(t *testing.T) {
	deps := &tools.Deps{Jobs: tools.NewJobs(1, nil)}
	o := serveOptions(deps, nil)
	if len(o.Background) != 1 || o.Background[0] != serve.Background(deps.Jobs) {
		t.Errorf("background work %v, want the batch jobs", o.Background)
	}
	if o.DrainTimeout != 30*time.Second || jobDrain != 30*time.Second {
		t.Errorf("drain bound %v", o.DrainTimeout)
	}
}

// SIGINT and SIGTERM stay caught from the engine's start to its stop: the
// first ends what is under way through the ctx, and a second after serve.Run
// has let go of its own hold — during the drain — is absorbed rather than
// ending the process before a spawned engine is stopped. A failure here kills
// the test binary, which go test reports as a failure.
func TestTheSignalsAreHeldUntilTheEngineIsStopped(t *testing.T) {
	stopped := false
	err := holdSignals(func(ctx context.Context) error {
		// serve.Run's own hold, released once Serve returns.
		inner, release := signal.NotifyContext(ctx, syscall.SIGTERM)
		defer release() // a failed run must not leave SIGTERM caught for the other tests
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case <-inner.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the first signal did not end the serving")
		}
		release()
		if ctx.Err() == nil {
			t.Error("the first signal did not cancel the outer ctx")
		}
		// The drain: a second signal arrives before the engine is stopped.
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
		stopped = true // sup.Stop
		return nil
	})
	if err != nil || !stopped {
		t.Errorf("holdSignals = %v, engine stopped %v", err, stopped)
	}
}

// runServe stops the engine inside holdSignals: the deferred sup.Stop sits
// in the function holdSignals runs, so the signals are still held while it
// reaps a spawned engine. Moved out, a second signal during the drain would
// end the process first (AGENTS.md).
func TestTheEngineIsStoppedWithinTheSignalHold(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "serve.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	inHold, outside := 0, 0
	ast.Inspect(file, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "runServe" {
			return true
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "holdSignals" && len(call.Args) == 1 {
				if lit, ok := call.Args[0].(*ast.FuncLit); ok {
					inHold += countSupStopDefers(lit.Body)
				}
				return false
			}
			return true
		})
		outside = countSupStopDefers(fn.Body) - inHold
		return false
	})
	if inHold != 1 || outside != 0 {
		t.Errorf("deferred sup.Stop: %d inside holdSignals, %d outside; want 1 and 0", inHold, outside)
	}
}

// countSupStopDefers counts the defers under n whose body calls sup.Stop.
func countSupStopDefers(n ast.Node) int {
	count := 0
	ast.Inspect(n, func(n ast.Node) bool {
		d, ok := n.(*ast.DeferStmt)
		if !ok {
			return true
		}
		ast.Inspect(d, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Stop" {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "sup" {
					count++
				}
			}
			return true
		})
		return true
	})
	return count
}
