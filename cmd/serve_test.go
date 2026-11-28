package cmd

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/mcp"
	"github.com/nlink-jp/mcp/client"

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
	orig := notifyContext
	t.Cleanup(func() { notifyContext = orig })
	var registered []os.Signal
	notifyContext = func(parent context.Context, sigs ...os.Signal) (context.Context, context.CancelFunc) {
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

// fakeJobs records the order of the cancellation and the wait.
type fakeJobs struct{ cancelled, waitedAfterCancel bool }

func (f *fakeJobs) Wait(time.Duration) bool { f.waitedAfterCancel = f.cancelled; return true }

// On its way out serve cancels the batch jobs and then waits for them,
// before the engine is stopped.
func TestDrainJobsCancelsThenWaits(t *testing.T) {
	f := &fakeJobs{}
	drainJobs(func() { f.cancelled = true }, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if !f.cancelled || !f.waitedAfterCancel {
		t.Errorf("cancelled %v, waited after the cancellation %v", f.cancelled, f.waitedAfterCancel)
	}
}
