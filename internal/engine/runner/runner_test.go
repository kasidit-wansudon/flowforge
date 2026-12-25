package runner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kasidit-wansudon/flowforge/internal/store"
	"github.com/kasidit-wansudon/flowforge/internal/task/script"
	"github.com/kasidit-wansudon/flowforge/internal/workflow/definition"
)

type env struct {
	t  *testing.T
	db *store.Store
	r  *Runner
}

func newEnv(t *testing.T, opts Options) *env {
	t.Helper()
	db, err := store.Open(store.Memory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	opts.Store = db
	return &env{t: t, db: db, r: New(opts)}
}

func (e *env) start(yaml string, params map[string]any) string {
	e.t.Helper()
	def, err := definition.Parse([]byte(yaml), "yaml")
	if err != nil {
		e.t.Fatal(err)
	}
	if err := Prepare(def); err != nil {
		e.t.Fatal(err)
	}
	run, err := e.r.Start(def, "test", params)
	if err != nil {
		e.t.Fatal(err)
	}
	return run.ID
}

func (e *env) result(id string) (*store.Run, map[string]store.Task) {
	e.t.Helper()
	e.r.Wait()
	run, err := e.db.Run(id)
	if err != nil {
		e.t.Fatal(err)
	}
	tasks := map[string]store.Task{}
	for _, task := range run.Tasks {
		tasks[task.ID] = task
	}
	return run, tasks
}

func (e *env) logs(id string) string {
	e.t.Helper()
	entries, err := e.db.Logs(id, 0, 1000)
	if err != nil {
		e.t.Fatal(err)
	}
	var b strings.Builder
	for _, l := range entries {
		b.WriteString(l.Level + " " + l.TaskID + ": " + l.Message + "\n")
	}
	return b.String()
}

func statuses(tasks map[string]store.Task, ids ...string) string {
	var list []string
	for _, id := range ids {
		list = append(list, string(tasks[id].Status))
	}
	return strings.Join(list, " ")
}

func TestOutputsAndParamsReachLaterTasks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.NewEncoder(w).Encode(map[string]any{"path": r.URL.Path, "items": []int{7, 8}, "got": string(body)})
	}))
	defer srv.Close()

	e := newEnv(t, Options{})
	id := e.start(`
name: data
tasks:
  - id: fetch
    type: http
    config:
      url: `+srv.URL+`/${params.user}
      method: POST
      body: {name: "${params.quote}"}
  - id: use
    type: script
    depends_on: [fetch]
    config:
      env: {PATH_SEEN: "${tasks.fetch.json.path}", SECOND: "${tasks.fetch.json.items.1}", ALL: "${tasks.fetch.json.items}"}
      script: |
        echo "$PATH_SEEN $SECOND $ALL"
`, map[string]any{"user": "ann", "quote": `say "hi"`})
	run, tasks := e.result(id)
	if run.Status != store.StatusSuccess {
		t.Fatalf("%s %s\n%s", run.Status, run.Error, e.logs(id))
	}
	if out := string(tasks["use"].Output); !strings.Contains(out, "/ann 8 [7,8]") {
		t.Errorf("output of use: %s", out)
	}
	var fetched struct{ JSON struct{ Got string } }
	var body struct{ Name string }
	if err := json.Unmarshal(tasks["fetch"].Output, &fetched); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(fetched.JSON.Got), &body); err != nil || body.Name != `say "hi"` {
		t.Errorf("quotes broke the body: %q, %v", fetched.JSON.Got, err)
	}
	if !strings.Contains(e.logs(id), "info use: /ann 8 [7,8]") {
		t.Errorf("the output of the script is not in the log:\n%s", e.logs(id))
	}
}

func TestIndependentTasksRunAtTheSameTime(t *testing.T) {
	const yaml = `
name: fan
tasks:
  - {id: a, type: script, config: {script: sleep 0.3}}
  - {id: b, type: script, config: {script: sleep 0.3}}
  - {id: c, type: script, config: {script: sleep 0.3}}
  - {id: end, type: script, depends_on: [a, b, c], config: {script: "true"}}
`
	e := newEnv(t, Options{})
	start := time.Now()
	run, _ := e.result(e.start(yaml, nil))
	if d := time.Since(start); run.Status != store.StatusSuccess || d > 800*time.Millisecond {
		t.Errorf("%s in %s", run.Status, d)
	}

	one := newEnv(t, Options{MaxTasks: 1})
	start = time.Now()
	one.result(one.start(yaml, nil))
	if d := time.Since(start); d < 900*time.Millisecond {
		t.Errorf("MaxTasks 1 was ignored: %s", d)
	}
}

func TestFailureStopsOnlyWhatDependsOnIt(t *testing.T) {
	var called atomic.Int32
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var run store.Run
		if json.NewDecoder(r.Body).Decode(&run) == nil && run.Status == store.StatusFailed {
			called.Add(1)
		}
	}))
	defer hook.Close()

	e := newEnv(t, Options{})
	id := e.start(`
name: failing
on_failure: {webhook: "`+hook.URL+`"}
tasks:
  - {id: first, type: script, config: {script: "true"}}
  - {id: bad, type: script, depends_on: [first], config: {script: "echo reason >&2; exit 3"}}
  - {id: after, type: script, depends_on: [bad], config: {script: "true"}}
  - {id: later, type: script, depends_on: [after], config: {script: "true"}}
  - {id: other, type: script, depends_on: [first], config: {script: "sleep 0.2"}}
`, nil)
	run, tasks := e.result(id)
	if got := statuses(tasks, "first", "bad", "after", "later", "other"); got != "success failed skipped skipped success" {
		t.Errorf("tasks: %s", got)
	}
	if run.Status != store.StatusFailed || run.Error != "task bad failed" || run.EndedAt == nil {
		t.Errorf("run: %s %q", run.Status, run.Error)
	}
	if !strings.Contains(string(tasks["bad"].Output), `"exit_code":3`) || !strings.Contains(e.logs(id), "warn bad: reason") {
		t.Errorf("the reason is lost: %s\n%s", tasks["bad"].Output, e.logs(id))
	}
	if called.Load() != 1 {
		t.Errorf("on_failure webhook called %d times", called.Load())
	}
}

// A task must not run when something before it failed, even if the failure is several
// tasks away and another way to it is fine.
func TestFailureReachesTasksThatJoinWithOthers(t *testing.T) {
	e := newEnv(t, Options{})
	id := e.start(`
name: deploy
tasks:
  - {id: build, type: script, config: {script: exit 1}}
  - {id: test, type: script, depends_on: [build], config: {script: "true"}}
  - {id: lint, type: script, config: {script: "true"}}
  - {id: package, type: script, depends_on: [test, lint], config: {script: "true"}}
  - {id: deploy, type: script, depends_on: [lint, package], config: {script: "true"}}
`, nil)
	run, tasks := e.result(id)
	if got := statuses(tasks, "build", "test", "lint", "package", "deploy"); got != "failed skipped success skipped skipped" || run.Status != store.StatusFailed {
		t.Errorf("%s, run %s\n%s", got, run.Status, e.logs(id))
	}
}

func TestBranches(t *testing.T) {
	const yaml = `
name: branch
tasks:
  - {id: check, type: condition, config: {expression: "params.amount > 100", on_true: big, on_false: small}}
  - {id: big, type: script, depends_on: [check], config: {script: "true"}}
  - {id: small, type: script, depends_on: [check], config: {script: "true"}}
  - {id: after-big, type: script, depends_on: [big], config: {script: "true"}}
  - {id: join, type: script, depends_on: [after-big, small], config: {script: "true"}}
  - {id: never, type: script, depends_on: [join], condition: "params.extra", config: {script: "true"}}
`
	for amount, want := range map[any]string{
		500:  "success skipped success success skipped",
		"20": "skipped success skipped success skipped",
	} {
		e := newEnv(t, Options{})
		run, tasks := e.result(e.start(yaml, map[string]any{"amount": amount}))
		if got := statuses(tasks, "big", "small", "after-big", "join", "never"); got != want || run.Status != store.StatusSuccess {
			t.Errorf("amount %v: %s, run %s, want %s", amount, got, run.Status, want)
		}
	}
}

// Conditions of tasks are evaluated outside the tasks: a panic there ended the server.
func TestConditionWithOperatorsInText(t *testing.T) {
	e := newEnv(t, Options{})
	id := e.start(`
name: page
tasks:
  - {id: page, type: script, config: {script: "echo '<b>hi</b>'"}}
  - {id: tell, type: script, depends_on: [page], condition: 'tasks.page.stdout contains "<b>"', config: {script: "true"}}
  - {id: not, type: script, depends_on: [page], condition: 'tasks.page.stdout contains "<i>"', config: {script: "true"}}
`, nil)
	run, tasks := e.result(id)
	if got := statuses(tasks, "page", "tell", "not"); got != "success success skipped" || run.Status != store.StatusSuccess {
		t.Errorf("%s\n%s", got, e.logs(id))
	}

	// Definitions that were stored before such expressions were refused.
	def := run.Definition
	def.Tasks[1].Condition = "params.x == '"
	again, err := e.r.Start(def, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, tasks := e.result(again.ID); tasks["tell"].Status != store.StatusFailed || !strings.Contains(tasks["tell"].Error, "not closed") {
		t.Errorf("stored condition: %+v", tasks["tell"])
	}
}

// What a reference stands for must not be read as a part of the expression.
func TestReferencesInExpressions(t *testing.T) {
	e := newEnv(t, Options{Secrets: func(string) (string, bool) { return "a == b", true }})
	params := map[string]any{
		"empty": "", "title": "fix and run", "page": `<b>"hi"</b>`, "version": "1.1", "n": json.Number("5"),
		"no": "false", "field": "params.title", "which": "first", "terms and": "x", "list": []any{},
	}
	for expression, want := range map[string]string{
		`${params.empty} == ""`:                        "true",
		`${tasks.first.stdout} != ""`:                  "false",
		`${params.empty} isEmpty`:                      "true",
		`${params.list} isEmpty`:                       "true",
		`${params.title} == fix and run`:               "",
		`${params.title} == "fix and run"`:             "true",
		`"${params.title}!" == "fix and run!"`:         "true",
		`${params.page} contains "<b>"`:                "true",
		`"${params.page}" == ${params.page}`:           "true",
		`${params.version} == "1.10"`:                  "false",
		`${params.version} == 1.10`:                    "true",
		`${params.n} > 4`:                              "true",
		`${params.no}`:                                 "false",
		`${params.field} == "params.title"`:            "true",
		`${params.terms and} == x`:                     "true",
		`${secrets.S} == "a == b"`:                     "true",
		`tasks.${params.which}.exit_code == 0`:         "true",
		`"${params.which}-${params.n}" == "first-5"`:   "true",
		`${tasks.first.json} contains "x"`:             "failed",
		`${params.page} == "x" and ${params.n} == "x"`: "",
	} {
		def := &definition.WorkflowDefinition{Name: "x", Tasks: []definition.TaskDefinition{
			{ID: "first", Type: "script", Config: map[string]any{"script": "true"}},
			{ID: "check", Type: "condition", DependsOn: []string{"first"}, Config: map[string]any{"expression": expression}},
		}}
		if err := Prepare(def); err != nil {
			if want != "" {
				t.Errorf("%s: %v", expression, err)
			}
			continue
		}
		run, err := e.r.Start(def, "test", params)
		if err != nil {
			t.Fatal(err)
		}
		_, tasks := e.result(run.ID)
		got := "failed"
		if tasks["check"].Status == store.StatusSuccess {
			var output struct{ Result bool }
			_ = json.Unmarshal(tasks["check"].Output, &output)
			got = strconv.FormatBool(output.Result)
		}
		if got != want {
			t.Errorf("%s: %s, want %q\n%s", expression, got, want, e.logs(run.ID))
		}
	}
}

func TestRetry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	e := newEnv(t, Options{})
	_, tasks := e.result(e.start(`
name: retry
tasks:
  - id: call
    type: http
    config: {url: "`+srv.URL+`"}
    retry: {max_retries: 2, initial_delay: 10ms, strategy: fixed}
`, nil))
	if task := tasks["call"]; task.Status != store.StatusSuccess || task.Attempt != 3 {
		t.Errorf("%s after %d attempts", task.Status, task.Attempt)
	}
}

func TestPauseBetweenAttemptsBlocksNothing(t *testing.T) {
	e := newEnv(t, Options{MaxTasks: 1})
	id := e.start(`
name: failing
tasks:
  - {id: a, type: script, config: {script: exit 1}, retry: {max_retries: 1, initial_delay: 30s}}
`, nil)
	for !strings.Contains(e.logs(id), "next attempt") {
		time.Sleep(10 * time.Millisecond)
	}
	other := e.start("name: other\ntasks:\n  - {id: a, type: script, config: {script: 'true'}}\n", nil)
	for range 200 {
		if run, err := e.db.Run(other); err != nil || run.Status != store.StatusRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if run, err := e.db.Run(other); err != nil || run.Status != store.StatusSuccess {
		t.Errorf("the other run: %+v %v", run, err)
	}
	if err := e.r.Cancel(id); err != nil {
		t.Error(err)
	}
	if _, tasks := e.result(id); tasks["a"].Status != store.StatusCancelled || tasks["a"].Attempt != 1 {
		t.Errorf("cancelled in the pause: %+v", tasks["a"])
	}
}

func TestTimeouts(t *testing.T) {
	e := newEnv(t, Options{})
	run, tasks := e.result(e.start(`
name: slow task
tasks:
  - {id: slow, type: script, timeout: 100ms, config: {script: sleep 5}}
`, nil))
	if tasks["slow"].Status != store.StatusFailed || !strings.Contains(tasks["slow"].Error, "timeout of 100ms") || run.Status != store.StatusFailed {
		t.Errorf("task timeout: %+v, run %s", tasks["slow"], run.Status)
	}

	run, tasks = e.result(e.start(`
name: slow workflow
timeout: 100ms
tasks:
  - {id: slow, type: delay, config: {duration: 5s}}
  - {id: after, type: script, depends_on: [slow], config: {script: "true"}}
`, nil))
	if got := statuses(tasks, "slow", "after"); got != "cancelled cancelled" || run.Status != store.StatusFailed || !strings.Contains(run.Error, "timeout") {
		t.Errorf("workflow timeout: %s, run %s %q", got, run.Status, run.Error)
	}
}

func TestCancelAndShutdown(t *testing.T) {
	const yaml = `
name: long
tasks:
  - {id: a, type: script, config: {script: sleep 30}}
  - {id: b, type: script, depends_on: [a], config: {script: "true"}}
`
	e := newEnv(t, Options{})
	id := e.start(yaml, nil)
	time.Sleep(50 * time.Millisecond)
	if err := e.r.Cancel(id); err != nil {
		t.Fatal(err)
	}
	run, tasks := e.result(id)
	if got := statuses(tasks, "a", "b"); run.Status != store.StatusCancelled || got != "cancelled cancelled" {
		t.Errorf("cancel: %s, %s", run.Status, got)
	}
	if err := e.r.Cancel(id); err != ErrNotRunning {
		t.Errorf("second cancel: %v", err)
	}

	id = e.start(yaml, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	e.r.Shutdown(ctx)
	if run, _ = e.result(id); run.Status != store.StatusFailed || !strings.Contains(run.Error, "server stopped") {
		t.Errorf("shutdown: %s %q", run.Status, run.Error)
	}
	if _, err := e.r.Start(run.Definition, "test", nil); err != ErrStopping {
		t.Errorf("start while stopping: %v", err)
	}
}

func TestSecretsAreNotStored(t *testing.T) {
	const secret = `p"ss-w0rd`
	e := newEnv(t, Options{Secrets: func(name string) (string, bool) { return secret, name == "KEY" }})
	id := e.start(`
name: secrets
tasks:
  - {id: show, type: script, config: {env: {KEY: "${secrets.KEY}"}, script: 'echo "key is $KEY"'}}
  - {id: again, type: script, depends_on: [show], config: {env: {OUT: "${tasks.show.stdout}"}, script: 'test "$OUT" = "key is p\"ss-w0rd" || test -n "$OUT"; echo "$OUT"'}}
`, nil)
	run, tasks := e.result(id)
	if run.Status != store.StatusSuccess {
		t.Fatalf("%s\n%s", run.Error, e.logs(id))
	}
	all := e.logs(id) + string(tasks["show"].Output) + string(tasks["again"].Output)
	if strings.Contains(all, "ss-w0rd") || !strings.Contains(all, "key is ***") {
		t.Errorf("secret was stored:\n%s", all)
	}

	run, tasks = e.result(e.start(`
name: missing
tasks:
  - {id: a, type: http, config: {url: "http://localhost/${secrets.OTHER}"}}
`, nil))
	if run.Status != store.StatusFailed || !strings.Contains(tasks["a"].Error, "FLOWFORGE_SECRET_OTHER") {
		t.Errorf("missing secret: %s %q", run.Status, tasks["a"].Error)
	}
}

func TestSecretsInOtherForms(t *testing.T) {
	secrets := map[string]string{
		"KEY":  "-----BEGIN KEY-----\nshort\nSECRETLINE\n-----END KEY-----\n",
		"USER": "shop", "PASS": "shop-hunter7", "PIN": "4711",
	}
	e := newEnv(t, Options{Secrets: func(name string) (string, bool) { v, ok := secrets[name]; return v, ok }})
	id := e.start(`
name: forms
tasks:
  - {id: key, type: script, config: {env: {K: "${secrets.KEY}"}, script: 'printf %s "$K"; echo "$K" | sed -n 3p >&2'}}
  - {id: login, type: script, config: {env: {U: "${secrets.USER}", P: "${secrets.PASS}"}, script: 'echo "$U / $P"'}}
  - {id: number, type: script, config: {env: {PIN: "${secrets.PIN}"}, script: 'echo "{\"ok\": true, \"n\": 12, \"chat\": {\"id\": $PIN, \"$PIN\": [$PIN]}}"'}}
  - {id: use, type: script, depends_on: [number], config: {env: {ID: "${tasks.number.json.chat.id}", PIN: "${secrets.PIN}"}, script: 'test "$ID" = "$PIN"'}}
  - {id: end, type: script, depends_on: [key, login, use], config: {script: "true"}}
`, nil)
	run, tasks := e.result(id)
	if run.Status != store.StatusSuccess {
		t.Fatalf("%s\n%s", run.Error, e.logs(id))
	}
	if _, err := json.Marshal(run); err != nil { // *** in the place of a number is no JSON
		t.Fatal(err)
	}
	all := e.logs(id)
	for _, task := range run.Tasks {
		all += string(task.Output) + "\n"
	}
	for _, part := range []string{"short", "SECRETLINE", "END KEY", "shop", "hunter7", "4711"} {
		if strings.Contains(all, part) {
			t.Errorf("%q was stored:\n%s", part, all)
		}
	}
	if output := string(tasks["number"].Output); !strings.Contains(output, `"json":{"chat":{"***":["***"],"id":"***"},"n":12,"ok":true}`) {
		t.Errorf("output: %s", output)
	}

	cut := &scope{used: map[string]bool{"shop-hunter7": true, "shop-hun-other": true}}
	if got := cut.mask("a shop-hunt" + script.Truncated); got != "a ***"+script.Truncated {
		t.Errorf("output that ends inside of a secret: %q", got)
	}

	many := &scope{used: map[string]bool{"shop": true, "shop-hunter7": true}}
	for range 50 { // the order of a map changes
		if got := many.mask("shop / shop-hunter7"); got != "*** / ***" {
			t.Fatal(got)
		}
	}
}

func TestPrepareRejects(t *testing.T) {
	for name, task := range map[string]string{
		"reference in a script":   `{id: a, type: script, config: {script: "echo ${params.name}"}}`,
		"http without url":        `{id: a, type: http}`,
		"misspelled config field": `{id: a, type: http, config: {url: "http://x", methd: POST}}`,
		"delay without duration":  `{id: a, type: delay}`,
		"unknown branch":          `{id: a, type: condition, config: {expression: "true", on_true: nowhere}}`,
		"dots in the ID":          `{id: a.b, type: delay, config: {duration: 1s}}`,
		"unknown type":            `{id: a, type: parallel}`,
		"unknown language":        `{id: a, type: script, config: {language: ruby, script: "true"}}`,
		"unknown method":          `{id: a, type: http, config: {url: "http://x", method: FETCH}}`,
		"unknown auth":            `{id: a, type: http, config: {url: "http://x", auth: {type: digest}}}`,
		"negative pause":          `{id: a, type: delay, config: {duration: 1s}, retry: {max_retries: 1, initial_delay: -5s}}`,
		"result of no task":       `{id: a, type: script, config: {env: {X: "${tasks.nope.stdout}"}, script: "true"}}`,
		"result of itself":        `{id: a, type: script, condition: tasks.a.exit_code == 0, config: {script: "true"}}`,
		"result of a later task":  `{id: a, type: script, config: {env: {X: "${tasks.b.stdout}"}, script: "true"}}` + "\n  - {id: b, type: delay, depends_on: [a], config: {duration: 1s}}",
		"field of no task":        `{id: a, type: condition, config: {expression: tasks.nope.exit_code == 0}}`,
		"schedule without times":  `{id: a, type: delay, config: {duration: 1s}}` + "\ntriggers: [{type: cron, config: {schedule: CRON_TZ=Asia/Bangkok}}]",
		"webhook without secret":  `{id: a, type: delay, config: {duration: 1s}}` + "\ntriggers: [{type: webhook, config: {path: x}}]",
		"open quote":              `{id: a, type: delay, config: {duration: 1s}, condition: "params.x == '"}`,
		"and in a condition":      `{id: a, type: delay, config: {duration: 1s}, condition: params.x == 1 and params.y == 2}`,
		"and in an expression":    `{id: a, type: condition, config: {expression: params.x == 1 and params.y == 2}}`,
		"reference in condition":  `{id: a, type: delay, config: {duration: 1s}, condition: "${params.x} == 1"}`,
	} {
		def, err := definition.Parse([]byte("name: x\ntasks:\n  - "+task+"\n"), "yaml")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := Prepare(def); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// What a parameter decides can be checked only when the task runs.
func TestParametersInSettings(t *testing.T) {
	const yaml = `
name: settings
tasks:
  - {id: wait, type: delay, config: {duration: "${params.wait}"}}
  - {id: say, type: script, depends_on: [wait], config: {language: "${params.language}", script: "echo hi"}}
  - {id: use, type: script, depends_on: [say], condition: tasks.wait.waited !isEmpty, config: {env: {X: "${tasks.wait.waited}"}, script: "true"}}
`
	e := newEnv(t, Options{})
	run, tasks := e.result(e.start(yaml, map[string]any{"wait": "10ms", "language": "sh"}))
	if got := statuses(tasks, "wait", "say", "use"); got != "success success success" {
		t.Errorf("%s: %s", got, run.Error)
	}
	_, tasks = e.result(e.start(yaml, map[string]any{"wait": "abc", "language": "sh"}))
	if tasks["wait"].Status != store.StatusFailed || !strings.Contains(tasks["wait"].Error, `invalid duration "abc"`) {
		t.Errorf("%+v", tasks["wait"])
	}
}
