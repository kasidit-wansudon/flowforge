// Package runner executes workflows: it starts tasks when their dependencies are
// done, as many at the same time as possible, and records everything in the store.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/kasidit-wansudon/flowforge/internal/engine/retry"
	"github.com/kasidit-wansudon/flowforge/internal/exactjson"
	"github.com/kasidit-wansudon/flowforge/internal/store"
	"github.com/kasidit-wansudon/flowforge/internal/task/condition"
	"github.com/kasidit-wansudon/flowforge/internal/workflow/definition"
)

// SecretPrefix is the prefix of environment variables that hold secrets.
const SecretPrefix = "FLOWFORGE_SECRET_"

var (
	errCancelled = errors.New("cancelled by a user")
	errStopped   = errors.New("the server stopped during this run")
	errTimeout   = errors.New("the workflow took longer than its timeout")
	// ErrNotRunning is returned when a run that ended is cancelled.
	ErrNotRunning = errors.New("this run has ended already")
	// ErrStopping is returned for new runs while the server shuts down.
	ErrStopping = errors.New("the server is stopping")
)

// Options configures a Runner.
type Options struct {
	Store *store.Store
	// MaxTasks limits the tasks that run at the same time in all runs together.
	MaxTasks int
	// Secrets defaults to environment variables with SecretPrefix.
	Secrets SecretSource
	// OnLog is called for every line that is added to the log of a run.
	OnLog func(runID string, entry store.LogEntry)
}

// handlerFunc does the work of one attempt. It ends soon after ctx does.
type handlerFunc func(ctx context.Context, config map[string]any) (any, error)

var handlers = map[string]handlerFunc{
	"http": runHTTP, "script": runScript, "condition": runCondition, "delay": runDelay,
}

// Runner executes workflows.
type Runner struct {
	store   *store.Store
	slots   chan struct{}
	secrets SecretSource
	onLog   func(string, store.LogEntry)

	mu       sync.Mutex
	active   map[string]context.CancelCauseFunc
	stopping bool
	wg       sync.WaitGroup
}

// EnvSecrets reads secrets from the environment.
func EnvSecrets(name string) (string, bool) { return os.LookupEnv(SecretPrefix + name) }

// New creates a Runner.
func New(opts Options) *Runner {
	if opts.MaxTasks < 1 {
		opts.MaxTasks = 10
	}
	if opts.Secrets == nil {
		opts.Secrets = EnvSecrets
	}
	r := &Runner{
		store:   opts.Store,
		slots:   make(chan struct{}, opts.MaxTasks),
		secrets: opts.Secrets,
		onLog:   opts.OnLog,
		active:  make(map[string]context.CancelCauseFunc),
	}
	return r
}

// Start begins a run and returns it at once. The definition must have passed Prepare.
func (r *Runner) Start(def *definition.WorkflowDefinition, trigger string, params map[string]any) (*store.Run, error) {
	if params == nil {
		params = map[string]any{}
	}
	run := &store.Run{
		ID: uuid.NewString(), WorkflowID: def.ID, WorkflowName: def.Name, WorkflowVersion: def.Version,
		Status: store.StatusRunning, Trigger: trigger, Params: params, Definition: def,
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopping {
		return nil, ErrStopping
	}
	if err := r.store.CreateRun(run); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	r.active[run.ID] = cancel
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.execute(ctx, run)
		r.mu.Lock()
		delete(r.active, run.ID)
		r.mu.Unlock()
		cancel(nil)
	}()
	return run, nil
}

// Cancel stops a run.
func (r *Runner) Cancel(runID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cancel, ok := r.active[runID]
	if !ok {
		return ErrNotRunning
	}
	cancel(errCancelled)
	return nil
}

// Wait blocks until all runs have ended.
func (r *Runner) Wait() { r.wg.Wait() }

// Shutdown accepts no new runs, waits for the current ones until ctx ends, and then
// stops them.
func (r *Runner) Shutdown(ctx context.Context) {
	r.mu.Lock()
	r.stopping = true
	r.mu.Unlock()

	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return
	case <-ctx.Done():
	}
	r.mu.Lock()
	for _, cancel := range r.active {
		cancel(errStopped)
	}
	r.mu.Unlock()
	<-done
}

// execution is the state of one run while it is active.
type execution struct {
	*Runner
	run    *store.Run
	scope  *scope
	status map[string]store.Status
	off    map[string]bool // tasks on the branch that a condition did not take
	broken map[string]bool // skipped tasks that a failed one comes before
}

type result struct {
	task   definition.TaskDefinition
	output any
	err    error
	tries  int
}

func (r *Runner) execute(ctx context.Context, run *store.Run) {
	def := run.Definition
	e := &execution{
		Runner: r,
		run:    run,
		scope: &scope{
			params: run.Params, tasks: map[string]any{}, secrets: r.secrets, used: map[string]bool{},
			run: map[string]any{"id": run.ID, "workflow_id": run.WorkflowID, "trigger": run.Trigger, "started_at": run.StartedAt.Format(time.RFC3339)},
		},
		status: make(map[string]store.Status, len(def.Tasks)),
		off:    map[string]bool{},
		broken: map[string]bool{},
	}
	for _, t := range def.Tasks {
		e.status[t.ID] = store.StatusPending
	}
	if def.Timeout.Duration > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeoutCause(ctx, def.Timeout.Duration, errTimeout)
		defer stop()
	}

	e.log("info", "", fmt.Sprintf("run started by %s, version %d, %d tasks", run.Trigger, run.WorkflowVersion, len(def.Tasks)))
	results := make(chan result)
	running := 0
	for {
		running += e.startReady(ctx, results)
		if running == 0 {
			break
		}
		res := <-results
		running--
		e.finish(ctx, res)
	}
	e.end(ctx)
}

// startReady starts or skips every task whose dependencies are done and returns how
// many it started. Skipping a task can make others ready, hence the outer loop.
func (e *execution) startReady(ctx context.Context, results chan<- result) (started int) {
	for changed := true; changed; {
		changed = false
		for _, t := range e.run.Definition.Tasks {
			if e.status[t.ID] != store.StatusPending {
				continue
			}
			if ctx.Err() != nil {
				e.set(store.Task{ID: t.ID, Status: store.StatusCancelled})
				continue
			}
			ready, skip := e.ready(t)
			if !ready {
				continue
			}
			changed = true
			if skip == "" && t.Condition != "" {
				met, err := e.met(ctx, t.Condition)
				if err != nil {
					e.log("error", t.ID, err.Error())
					e.set(store.Task{ID: t.ID, Status: store.StatusFailed, Error: err.Error()})
					continue
				}
				if !met {
					skip = "its condition is not met: " + t.Condition
				}
			}
			if skip != "" {
				e.log("info", t.ID, "skipped, "+skip)
				e.set(store.Task{ID: t.ID, Status: store.StatusSkipped})
				continue
			}
			if e.start(ctx, t, results) {
				started++
			}
		}
	}
	return started
}

// ready reports whether all dependencies of a task have ended and, if the task must
// not run, why. A task that joins several branches runs if one of them was taken.
func (e *execution) ready(t definition.TaskDefinition) (ready bool, skip string) {
	succeeded := len(t.DependsOn) == 0
	for _, dep := range t.DependsOn {
		switch e.status[dep] {
		case store.StatusPending, store.StatusRunning:
			return false, ""
		case store.StatusSuccess:
			succeeded = true
		case store.StatusSkipped:
			if e.broken[dep] {
				skip = "a task before " + dep + " did not succeed"
				e.broken[t.ID] = true
			}
		default:
			skip = "task " + dep + " did not succeed"
			e.broken[t.ID] = true
		}
	}
	if skip == "" && !succeeded {
		skip = "all tasks before it were skipped"
	}
	if skip == "" && e.off[t.ID] {
		skip = "the other branch was taken"
	}
	return true, skip
}

func (e *execution) inputs() map[string]any {
	tasks := make(map[string]any, len(e.scope.tasks))
	for id, output := range e.scope.tasks {
		tasks[id] = output
	}
	return map[string]any{"params": e.scope.params, "run": e.scope.run, "tasks": tasks}
}

func (e *execution) met(ctx context.Context, expression string) (met bool, err error) {
	defer func() { // nothing else stops a panic here, it would end the server
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v", p)
		}
	}()
	res, err := condition.NewConditionHandler().EvaluateWithResult(ctx, condition.ConditionConfig{Expression: expression}, e.inputs())
	if err != nil {
		return false, err
	}
	return res.Result, nil
}

// start runs a task in the background and reports whether it did.
func (e *execution) start(ctx context.Context, t definition.TaskDefinition, results chan<- result) bool {
	config, err := e.scope.expand(t.Config)
	if err != nil {
		e.log("error", t.ID, err.Error())
		e.set(store.Task{ID: t.ID, Status: store.StatusFailed, Error: err.Error()})
		return false
	}
	e.status[t.ID] = store.StatusRunning
	if err := e.store.StartTask(e.run.ID, t.ID); err != nil {
		slog.Error("cannot store task state", "run", e.run.ID, "task", t.ID, "err", err)
	}

	// Copies: the maps of the scope change while the task runs.
	inputs := e.inputs()
	seen := &scope{params: e.scope.params, run: e.scope.run, tasks: inputs["tasks"].(map[string]any), secrets: e.scope.secrets, used: maps.Clone(e.scope.used)}

	taskConfig, _ := config.(map[string]any)
	if expression, ok := t.Config["expression"]; ok && t.Type == "condition" {
		taskConfig["expression"] = expression // filled in after it was split
	}
	timeout := t.Timeout.Duration
	if timeout == 0 && t.Type != "delay" {
		timeout = defaultTaskTimeout
	}

	go func() {
		res := result{task: t}
		defer func() { results <- res }()

		log := func(level, message string) { e.write(level, t.ID, seen.mask(message)) }
		ctx := context.WithValue(ctx, callKey{}, &call{log: log, mask: seen.mask, inputs: inputs, fill: seen.fill})
		policy := retryPolicy(t.Retry)
		needsSlot := t.Type != "delay" // waiting needs none, also between two attempts
		for {
			if needsSlot {
				select {
				case e.slots <- struct{}{}:
				case <-ctx.Done():
					res.err = context.Cause(ctx)
					return
				}
			}
			log("info", fmt.Sprintf("started, attempt %d", res.tries+1))
			res.output, res.err = attempt(ctx, handlers[t.Type], taskConfig, timeout)
			res.tries++
			if needsSlot {
				<-e.slots
			}
			if res.err == nil || ctx.Err() != nil {
				return
			}
			log("error", res.err.Error())
			if policy == nil || !policy.ShouldRetry(res.tries-1, res.err) {
				return
			}
			wait := policy.NextDelay(res.tries - 1)
			log("warn", "next attempt in "+wait.Round(time.Millisecond).String())
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return
			}
		}
	}()
	return true
}

// attempt runs a handler once, with its own timeout.
func attempt(ctx context.Context, handler handlerFunc, config map[string]any, timeout time.Duration) (output any, err error) {
	limited := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		limited, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v", p)
		}
		if err != nil && ctx.Err() == nil && errors.Is(limited.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("the task took longer than its timeout of %s", timeout)
		}
	}()
	return handler(limited, config)
}

func retryPolicy(c *definition.RetryConfig) retry.Policy {
	if c == nil || c.MaxRetries == 0 {
		return nil
	}
	p := retry.RetryPolicy{
		MaxRetries: c.MaxRetries, InitialDelay: c.InitialDelay.Duration, MaxDelay: c.MaxDelay.Duration,
		Multiplier: c.Multiplier, Strategy: retry.Strategy(c.Strategy),
	}
	if p.InitialDelay == 0 {
		p.InitialDelay = time.Second
	}
	if p.MaxDelay == 0 {
		p.MaxDelay = 5 * time.Minute
	}
	if c.Strategy == "fixed" {
		p.Strategy = retry.StrategyConstant
	}
	return retry.PolicyFromConfig(p)
}

// finish records the result of a task that ran.
func (e *execution) finish(ctx context.Context, res result) {
	t := store.Task{ID: res.task.ID, Attempt: res.tries, Status: store.StatusSuccess}
	if res.output != nil {
		// Through JSON, so that later tasks see what the API shows.
		if data, err := json.Marshal(res.output); err == nil {
			var value any
			_ = exactjson.Unmarshal(data, &value)
			e.scope.tasks[t.ID] = value
			t.Output, _ = json.Marshal(e.scope.maskValue(value))
		}
	}

	switch cause := context.Cause(ctx); {
	case res.err == nil:
		e.log("info", t.ID, "done")
	case cause != nil:
		t.Status = store.StatusCancelled
		e.log("warn", t.ID, "stopped: "+cause.Error())
	default:
		t.Status = store.StatusFailed
		t.Error = e.scope.mask(res.err.Error())
	}
	e.set(t)

	if res.task.Type == "condition" && t.Status == store.StatusSuccess {
		cfg, _ := condition.ParseConfig(res.task.Config)
		output, _ := e.scope.tasks[t.ID].(map[string]any)
		taken, _ := output["branch"].(string)
		for _, branch := range []string{cfg.OnTrue, cfg.OnFalse} {
			if branch != "" && branch != taken {
				e.off[branch] = true
			}
		}
	}
}

// end records the result of the run.
func (e *execution) end(ctx context.Context) {
	status, message := store.StatusSuccess, ""
	for _, t := range e.run.Definition.Tasks {
		if e.status[t.ID] == store.StatusFailed {
			status, message = store.StatusFailed, "task "+t.ID+" failed"
			break
		}
	}
	if cause := context.Cause(ctx); cause != nil && e.anyCancelled() {
		status, message = store.StatusFailed, cause.Error()
		if errors.Is(cause, errCancelled) {
			status = store.StatusCancelled
		}
	}

	e.log("info", "", "run ended: "+string(status))
	if err := e.store.EndRun(e.run.ID, status, message); err != nil {
		slog.Error("cannot store run", "run", e.run.ID, "err", err)
	}
	if on := e.run.Definition.OnFailure; status == store.StatusFailed && on != nil && on.Webhook != "" {
		e.notify(on.Webhook)
	}
}

func (e *execution) anyCancelled() bool {
	for _, s := range e.status {
		if s == store.StatusCancelled {
			return true
		}
	}
	return false
}

// notify sends the failed run to the webhook of the workflow.
func (e *execution) notify(webhook string) {
	err := func() error {
		url, err := e.scope.expandString(webhook)
		if err != nil {
			return err
		}
		run, err := e.store.Run(e.run.ID)
		if err != nil {
			return err
		}
		run.Definition = nil
		body, err := json.Marshal(run)
		if err != nil {
			return err
		}
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Post(url, "application/json", bytes.NewReader(body))
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("answer %s", resp.Status)
		}
		return nil
	}()
	if err != nil {
		e.log("error", "", "on_failure webhook: "+err.Error())
		return
	}
	e.log("info", "", "on_failure webhook was called")
}

func (e *execution) set(t store.Task) {
	e.status[t.ID] = t.Status
	if err := e.store.EndTask(e.run.ID, t); err != nil {
		slog.Error("cannot store task state", "run", e.run.ID, "task", t.ID, "err", err)
	}
}

func (e *execution) log(level, taskID, message string) {
	e.write(level, taskID, e.scope.mask(message))
}

// write stores a line whose secrets are masked already.
func (e *execution) write(level, taskID, message string) {
	entry, err := e.store.Log(e.run.ID, level, taskID, message)
	if err != nil {
		slog.Error("cannot store log line", "run", e.run.ID, "err", err)
	}
	if e.onLog != nil {
		e.onLog(e.run.ID, entry)
	}
}
