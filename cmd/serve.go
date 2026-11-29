package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/nlink-jp/mcptool"
	"github.com/nlink-jp/mcptool/serve"
	"github.com/spf13/cobra"

	"github.com/nlink-jp/voice-studio-mcp/internal/config"
	"github.com/nlink-jp/voice-studio-mcp/internal/engine"
	"github.com/nlink-jp/voice-studio-mcp/internal/logging"
	"github.com/nlink-jp/voice-studio-mcp/internal/tools"
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start the MCP stdio server",
	Long:  "Read JSON-RPC messages from stdin and serve MCP tool calls. This is the default when no subcommand is given.",
	RunE:  runServe,
}

func runServe(cmd *cobra.Command, args []string) error {
	cfg, _, err := resolveConfig(configPath)
	if err != nil {
		return err
	}

	logger, logFile, err := logging.Setup(cfg.Server.LogLevel, cfg.Server.LogFile)
	if err != nil {
		return err
	}
	if logFile != nil {
		defer logFile.Close()
	}

	client := engine.NewClient(cfg.Engine.URL,
		time.Duration(cfg.Engine.RequestTimeoutSeconds)*time.Second)
	sup := engine.NewSupervisor(client, logger, engine.SupervisorOpts{
		Mode:            cfg.Engine.Mode,
		Command:         cfg.Engine.Command,
		Args:            cfg.Engine.Args,
		StartupTimeout:  time.Duration(cfg.Engine.StartupTimeoutSeconds) * time.Second,
		ShutdownTimeout: time.Duration(cfg.Engine.ShutdownTimeoutSeconds) * time.Second,
	})

	// SIGINT and SIGTERM end the engine's start-up too; once serving, they
	// are serve.Run's.
	startCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err = sup.Start(startCtx)
	stopSignals()
	if err != nil {
		return fmt.Errorf("engine startup: %w", err)
	}
	// Reap a spawned engine on exit; attached engines are left running. The
	// defer runs after serve.Run has stopped and drained the batch jobs, so
	// no line is still synthesizing with the engine it stops.
	defer func() {
		if err := sup.Stop(context.Background()); err != nil {
			logger.Warn("engine shutdown", "err", err)
		}
	}()

	srv, deps, err := newServer(cfg, client, logger)
	if err != nil {
		return err
	}
	logger.Info("serving MCP over stdio", "version", Version, "engine", cfg.Engine.URL)
	// serve.Run returns nil for EOF and for SIGINT/SIGTERM. On its way out it
	// stops the batch jobs and waits up to jobDrain for the lines in flight to
	// finish their writes; a client that closed stdin can no longer collect a
	// result, so EOF stops them as a signal does (ADR-0017).
	return serve.Run(context.Background(), srv, serveOptions(deps, logger))
}

// newServer is the one place the MCP server is built: mcptool's defaults
// (one call at a time, a queue of 256) are the values this server always ran
// with (ADR-0016, ADR-0017).
func newServer(cfg *config.Config, client *engine.Client, logger *slog.Logger) (*mcptool.Server, *tools.Deps, error) {
	srv, err := mcptool.New(mcptool.Info{Name: "voice-studio-mcp", Version: Version, Instructions: tools.Instructions},
		mcptool.Options{Logger: logger})
	if err != nil {
		return nil, nil, err
	}
	deps, err := registerTools(srv, cfg, client, logger)
	if err != nil {
		return nil, nil, err
	}
	return srv, deps, nil
}

// serveOptions are serve.Run's options: the process's streams, the batch
// jobs as the background work to stop and drain, and the drain bound.
func serveOptions(deps *tools.Deps, logger *slog.Logger) serve.Options {
	return serve.Options{
		Stdin:        serveStdin,
		Stdout:       serveStdout,
		Background:   []serve.Background{deps.Jobs},
		DrainTimeout: jobDrain,
		Logger:       logger,
	}
}

// jobDrain bounds how long the server waits, on its way out, for stopped
// jobs to finish the lines in flight.
const jobDrain = 30 * time.Second

// serveStdin and serveStdout are the process's streams; tests stand in for
// them.
var (
	serveStdin  io.Reader = os.Stdin
	serveStdout io.Writer = os.Stdout
)

// resolveConfig loads the explicit config path, or searches the default
// locations, or falls back to built-in defaults. The second return value is
// the file actually used ("" for defaults).
func resolveConfig(explicit string) (*config.Config, string, error) {
	if explicit != "" {
		cfg, err := config.Load(explicit)
		return cfg, explicit, err
	}
	candidates := []string{"config.toml"}
	if dir := configDir(); dir != "" {
		candidates = []string{filepath.Join(dir, "config.toml"), "config.toml"}
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			cfg, err := config.Load(c)
			return cfg, c, err
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, "", fmt.Errorf("stat %s: %w", c, err)
		}
	}
	return config.Default(), "", nil
}

func init() {
	rootCmd.AddCommand(serveCmd)
	rootCmd.RunE = runServe
}
