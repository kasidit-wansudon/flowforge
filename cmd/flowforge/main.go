// Command flowforge runs workflows: as a server with a web page, or a single file in
// the terminal.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kasidit-wansudon/flowforge/internal/engine/runner"
	"github.com/kasidit-wansudon/flowforge/internal/exactjson"
	"github.com/kasidit-wansudon/flowforge/internal/server"
	"github.com/kasidit-wansudon/flowforge/internal/store"
	"github.com/kasidit-wansudon/flowforge/internal/workflow/definition"
)

var version = "dev"

const usage = `FlowForge runs workflows written in YAML.

  flowforge serve [flags]                          server with API and web page
  flowforge run [-p name=value]... workflow.yaml   run one file here and show its log
                                                   (-params file.json for nested values)
  flowforge validate workflow.yaml...              check files without running them
  flowforge version

flowforge serve -h shows the flags of the server.
`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "flowforge:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return nil
	}
	switch args[0] {
	case "serve":
		return serve(args[1:])
	case "run":
		return runFile(args[1:], out)
	case "validate":
		return validate(args[1:], out)
	case "version":
		fmt.Fprintln(out, version)
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(out, usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
}

func load(path string) (*definition.WorkflowDefinition, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	format := "yaml"
	if filepath.Ext(path) == ".json" {
		format = "json"
	}
	def, err := definition.Parse(data, format)
	if err != nil {
		return nil, err
	}
	return def, runner.Prepare(def)
}

func validate(files []string, out io.Writer) error {
	if len(files) == 0 {
		return errors.New("validate needs at least one file")
	}
	failed := false
	for _, file := range files {
		if _, err := load(file); err != nil {
			fmt.Fprintf(out, "%s: %v\n", file, err)
			failed = true
			continue
		}
		fmt.Fprintf(out, "%s: ok\n", file)
	}
	if failed {
		return errors.New("some files are not valid")
	}
	return nil
}

func runFile(args []string, out io.Writer) error {
	params := map[string]any{}
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.Func("p", "parameter as `name=value`, may be repeated", func(s string) error {
		name, value, ok := strings.Cut(s, "=")
		if !ok || name == "" {
			return errors.New("expected name=value")
		}
		params[name] = value
		return nil
	})
	flags.Func("params", "JSON `file` with parameters", func(path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return exactjson.Unmarshal(data, &params)
	})
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("run needs exactly one file")
	}
	def, err := load(flags.Arg(0))
	if err != nil {
		return err
	}

	db, err := store.Open(store.Memory)
	if err != nil {
		return err
	}
	defer db.Close()
	r := runner.New(runner.Options{Store: db, OnLog: func(_ string, e store.LogEntry) {
		task := e.TaskID
		if task == "" {
			task = "-"
		}
		fmt.Fprintf(out, "%s %-5s %-16s %s\n", e.Timestamp.Local().Format("15:04:05"), e.Level, task, e.Message)
	}})
	started, err := r.Start(def, "cli", params)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, func() { _ = r.Cancel(started.ID) })
	r.Wait()

	result, err := db.Run(started.ID)
	if err != nil {
		return err
	}
	if result.Status != store.StatusSuccess {
		return fmt.Errorf("run %s: %s", result.Status, result.Error)
	}
	return nil
}

func serve(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := flags.String("addr", env("FLOWFORGE_ADDR", "127.0.0.1:8080"), "address to listen on (FLOWFORGE_ADDR)")
	path := flags.String("db", env("FLOWFORGE_DB", "data/flowforge.db"), "database file (FLOWFORGE_DB)")
	ui := flags.String("ui", env("FLOWFORGE_UI", "frontend/dist"), "folder of the built web page (FLOWFORGE_UI)")
	maxTasks := flags.Int("max-tasks", 10, "tasks that may run at the same time")
	if err := flags.Parse(args); err != nil {
		return err
	}
	token := os.Getenv("FLOWFORGE_TOKEN")
	if err := server.CheckAddress(*addr, token); err != nil {
		return err
	}

	db, err := store.Open(*path)
	if err != nil {
		return err
	}
	defer db.Close()
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	// Only now: with a busy address the runs may belong to a server that is working.
	if n, err := db.FailInterrupted(); err != nil {
		return err
	} else if n > 0 {
		slog.Warn("runs were interrupted when the server stopped", "count", n)
	}

	r := runner.New(runner.Options{Store: db, MaxTasks: *maxTasks})
	s, err := server.New(server.Options{Store: db, Runner: r, Token: token, UIDir: *ui, Version: version})
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	failed := make(chan error, 1)
	go func() {
		slog.Info("listening", "address", "http://"+listener.Addr().String(), "version", version)
		if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			failed <- err
		}
	}()
	s.StartTriggers()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	slog.Info("stopping, active runs have 20 seconds to end")
	s.StopTriggers()
	grace, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r.Shutdown(grace)
	closing, cancelClosing := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelClosing()
	return srv.Shutdown(closing)
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
