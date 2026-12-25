package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kasidit-wansudon/flowforge/internal/engine/runner"
	"github.com/kasidit-wansudon/flowforge/internal/store"
)

const hello = `
name: Hello
triggers:
  - {type: webhook, config: {path: hello, secret: "${secrets.HOOK}"}}
tasks:
  - {id: say, type: script, config: {env: {WHO: "${params.who}"}, script: 'echo "hello $WHO"'}}
`

type client struct {
	t      *testing.T
	url    string
	token  string
	runner *runner.Runner
	db     *store.Store
}

func newClient(t *testing.T, token string) *client {
	t.Helper()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	secrets := func(name string) (string, bool) { return "hook-secret", name == "HOOK" }
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	r := runner.New(runner.Options{Store: db, Secrets: secrets})
	ui := t.TempDir()
	if err := os.WriteFile(filepath.Join(ui, "index.html"), []byte("<title>page</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Store: db, Runner: r, Secrets: secrets, Token: token, UIDir: ui})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		srv.Close()
		r.Wait()
		_ = db.Close()
	})
	return &client{t: t, url: srv.URL, token: token, runner: r, db: db}
}

func (c *client) do(method, path, contentType, body string, result any, header ...string) int {
	c.t.Helper()
	req, err := http.NewRequest(method, c.url+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		if header[i] == "Host" {
			req.Host = header[i+1]
		}
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if result != nil {
		if err := json.Unmarshal(data, result); err != nil {
			c.t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, data)
		}
	}
	return resp.StatusCode
}

func (c *client) waitRun(id string) store.Run {
	c.t.Helper()
	for range 100 {
		var run store.Run
		if status := c.do("GET", "/api/v1/runs/"+id, "", "", &run); status != 200 {
			c.t.Fatalf("get run: %d", status)
		}
		if run.Status != store.StatusRunning {
			return run
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.t.Fatal("run did not end")
	return store.Run{}
}

func TestWorkflowLifecycle(t *testing.T) {
	c := newClient(t, "")
	var wf store.Workflow
	if status := c.do("POST", "/api/v1/workflows", "application/yaml", hello, &wf); status != 201 || wf.ID != "hello" || wf.Version != 1 {
		t.Fatalf("create: %d %+v", status, wf)
	}
	if status := c.do("POST", "/api/v1/workflows", "application/yaml", hello, nil); status != 409 {
		t.Errorf("same ID again: %d", status)
	}
	var problem struct{ Error string }
	if status := c.do("POST", "/api/v1/workflows", "application/yaml", "name: x\ntasks: [{id: a, type: http}]", &problem); status != 400 || !strings.Contains(problem.Error, "url is required") {
		t.Errorf("invalid: %d %q", status, problem.Error)
	}

	// Run it, read the log, run it again.
	var started struct {
		RunID string `json:"run_id"`
	}
	if status := c.do("POST", "/api/v1/workflows/hello/trigger", "application/json", `{"params":{"who":"world"}}`, &started); status != 202 {
		t.Fatalf("trigger: %d", status)
	}
	run := c.waitRun(started.RunID)
	if run.Status != store.StatusSuccess || run.Tasks[0].Status != store.StatusSuccess {
		t.Errorf("run: %+v", run)
	}
	var logs []store.LogEntry
	c.do("GET", "/api/v1/runs/"+run.ID+"/logs", "", "", &logs)
	found := false
	for _, l := range logs {
		found = found || l.Message == "hello world"
	}
	if !found {
		t.Errorf("log: %+v", logs)
	}
	if status := c.do("POST", "/api/v1/runs/"+run.ID+"/cancel", "", "", nil); status != 409 {
		t.Errorf("cancel an ended run: %d", status)
	}
	if status := c.do("POST", "/api/v1/runs/"+run.ID+"/retry", "", "", &started); status != 202 || c.waitRun(started.RunID).Params["who"] != "world" {
		t.Errorf("retry: %d", status)
	}

	// Change it and look at the lists.
	changed := strings.Replace(hello, "name: Hello", "name: Hello again", 1)
	if status := c.do("PUT", "/api/v1/workflows/hello", "application/yaml", changed, &wf); status != 200 || wf.Version != 2 || wf.ID != "hello" || wf.Name != "Hello again" {
		t.Errorf("update: %d %+v", status, wf)
	}
	var list struct {
		Data  []store.Workflow
		Total int
	}
	c.do("GET", "/api/v1/workflows?search=AGAIN", "", "", &list)
	if list.Total != 1 || len(list.Data) != 1 {
		t.Errorf("search: %+v", list)
	}
	var stats store.Stats
	c.do("GET", "/api/v1/stats", "", "", &stats)
	if stats.Workflows != 1 || stats.ByStatus[store.StatusSuccess] != 2 || stats.SuccessRate == nil || *stats.SuccessRate != 100 || len(stats.RecentRuns) != 2 || stats.Hours[23].Success+stats.Hours[22].Success != 2 {
		t.Errorf("stats: %+v", stats)
	}

	if status := c.do("DELETE", "/api/v1/workflows/hello", "", "", nil); status != 204 {
		t.Errorf("delete: %d", status)
	}
	if status := c.do("GET", "/api/v1/workflows/hello", "", "", nil); status != 404 {
		t.Errorf("deleted workflow: %d", status)
	}
	if status := c.do("GET", "/api/v1/runs/"+run.ID, "", "", nil); status != 200 {
		t.Errorf("runs of a deleted workflow must stay: %d", status)
	}
}

func TestChangesAtTheSameTime(t *testing.T) {
	c := newClient(t, "")
	const n = 20
	each := func(request func(i int) int) map[int]int {
		answers := make(chan int, n)
		for i := range n {
			go func() { answers <- request(i) }()
		}
		count := map[int]int{}
		for range n {
			count[<-answers]++
		}
		return count
	}
	named := func(i int) string { return strings.Replace(hello, "name: Hello", fmt.Sprintf("name: Hello %d", i), 1) }

	if got := each(func(i int) int { return c.do("POST", "/api/v1/workflows", "application/yaml", named(i), nil) }); got[201] != 1 || got[400] != n-1 {
		t.Errorf("workflows with one webhook address: %v", got)
	}
	var list struct{ Data []store.Workflow }
	c.do("GET", "/api/v1/workflows", "", "", &list)
	path := "/api/v1/workflows/" + list.Data[0].ID

	versions := make([]store.Workflow, n)
	if got := each(func(i int) int { return c.do("PUT", path, "application/yaml", named(i), &versions[i]) }); got[200] != n {
		t.Errorf("updates: %v", got)
	}
	seen := map[int]bool{}
	for _, v := range versions {
		seen[v.Definition.Version] = true
	}
	wf, err := c.db.Workflow(list.Data[0].ID)
	if err != nil || len(seen) != n || wf.Version != n+1 {
		t.Errorf("%d versions for %d updates, now %+v, %v", len(seen), n, wf, err)
	}

	// Two people who have opened the same version: only the first can save.
	base := []string{"If-Match", fmt.Sprint(n + 1)}
	if got := each(func(i int) int { return c.do("PUT", path, "application/yaml", named(i), nil, base...) }); got[200] != 1 || got[412] != n-1 {
		t.Errorf("updates of one version: %v", got)
	}
	if got := c.do("PUT", path, "application/yaml", named(1), nil, "If-Match", "x"); got != 400 {
		t.Errorf("If-Match: x: %d", got)
	}
}

func TestWebhook(t *testing.T) {
	c := newClient(t, "token")
	c.do("POST", "/api/v1/workflows", "application/yaml", hello, nil)
	body := `{"who":"hook"}`
	mac := hmac.New(sha256.New, []byte("hook-secret"))
	mac.Write([]byte(body))
	signature := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	outside := *c
	outside.token = "" // callers of a webhook do not have the API token
	call := func(path, body string, header ...string) int {
		return outside.do("POST", path, "application/json", body, nil, header...)
	}
	if got := call("/hooks/hello", body); got != 401 {
		t.Errorf("without secret: %d", got)
	}
	if got := call("/hooks/hello", body, "X-Webhook-Secret", "wrong"); got != 401 {
		t.Errorf("wrong secret: %d", got)
	}
	if got := call("/hooks/hello", body+" ", "X-Hub-Signature-256", signature); got != 401 {
		t.Errorf("signature of another body: %d", got)
	}
	if got := call("/hooks/hello", body, "X-Webhook-Secret", "hook-secret"); got != 202 {
		t.Errorf("secret: %d", got)
	}
	if got := call("/hooks/hello", body, "X-Hub-Signature-256", signature); got != 202 {
		t.Errorf("signature: %d", got)
	}
	if got := call("/hooks/other", body, "X-Webhook-Secret", "hook-secret"); got != 404 {
		t.Errorf("unknown path: %d", got)
	}

	other := strings.Replace(hello, "name: Hello", "name: Other", 1)
	if got := c.do("POST", "/api/v1/workflows", "application/yaml", other, nil); got != 400 {
		t.Errorf("path used twice: %d", got)
	}
	if got := c.do("PUT", "/api/v1/workflows/hello/status", "application/json", `{"status":"inactive"}`, nil); got != 200 {
		t.Errorf("deactivate: %d", got)
	}
	if got := call("/hooks/hello", body, "X-Webhook-Secret", "hook-secret"); got != 404 {
		t.Errorf("inactive workflow: %d", got)
	}
}

// 19 digits do not fit into a float64.
func TestLongNumbersArriveUnchanged(t *testing.T) {
	const id = "1234567890123456789"
	c := newClient(t, "")
	if status := c.do("POST", "/api/v1/workflows", "application/json", `{"name": "Numbers", "tasks": [
		{"id": "make", "type": "script", "config": {"env": {"ID": "${params.id}"}, "script": "echo \"{\\\"id\\\": $ID}\""}},
		{"id": "use", "type": "script", "depends_on": ["make"], "config": {"env": {"ID": "${tasks.make.json.id}"}, "script": "echo got $ID"},
		 "condition": "tasks.make.json.id == `+id+`"},
		{"id": "send", "type": "http", "depends_on": ["make"], "config": {"url": "`+c.url+`/api/v1/health", "body": {"id": `+id+`}}}]}`, nil); status != 201 {
		t.Fatalf("create: %d", status)
	}
	wf, err := c.db.Workflow("numbers")
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := json.Marshal(wf.Definition.Tasks[2].Config["body"]); string(body) != `{"id":`+id+`}` {
		t.Errorf("stored body: %s", body)
	}

	var started struct {
		RunID string `json:"run_id"`
	}
	c.do("POST", "/api/v1/workflows/numbers/trigger", "application/json", `{"params": {"id": `+id+`}}`, &started)
	check := func() {
		t.Helper()
		run := c.waitRun(started.RunID)
		if output := string(run.Tasks[1].Output); run.Status != store.StatusSuccess || !strings.Contains(output, `"got `+id+`"`) {
			t.Errorf("%s: %s", run.Status, output)
		}
	}
	check()
	c.do("POST", "/api/v1/runs/"+started.RunID+"/retry", "", "", &started)
	check()
}

func TestToken(t *testing.T) {
	c := newClient(t, "right")
	if got := c.do("GET", "/api/v1/runs", "", "", nil); got != 200 {
		t.Errorf("right token: %d", got)
	}
	for _, token := range []string{"", "wrong"} {
		c.token = token
		if got := c.do("GET", "/api/v1/runs", "", "", nil); got != 401 {
			t.Errorf("token %q: %d", token, got)
		}
	}
	if got := c.do("GET", "/api/v1/health", "", "", nil); got != 200 {
		t.Errorf("health: %d", got)
	}
}

// Without a token the API is open to programs on the same computer, but pages in its
// browser must not be able to create workflows.
func TestWithoutTokenOtherSitesAreRefused(t *testing.T) {
	c := newClient(t, "")
	for name, header := range map[string][]string{
		"another site":        {"Origin", "https://evil.example", "Sec-Fetch-Site", "cross-site"},
		"another name for us": {"Host", "evil.example"},
	} {
		if got := c.do("POST", "/api/v1/workflows", "application/yaml", hello, nil, header...); got != 403 {
			t.Errorf("%s: %d", name, got)
		}
	}
	if got := c.do("POST", "/api/v1/workflows", "text/plain", hello, nil); got != 415 {
		t.Errorf("text/plain: %d", got)
	}
}

func TestCheckAddress(t *testing.T) {
	for _, c := range []struct {
		addr, token string
		ok          bool
	}{
		{"127.0.0.1:8080", "", true}, {"localhost:8080", "", true}, {"[::1]:8080", "", true},
		{":8080", "", false}, {"0.0.0.0:8080", "", false}, {":8080", "token", true}, {"8080", "token", false},
	} {
		if err := CheckAddress(c.addr, c.token); (err == nil) != c.ok {
			t.Errorf("%q with token %q: %v", c.addr, c.token, err)
		}
	}
}

func TestPageIsServedForItsRoutes(t *testing.T) {
	c := newClient(t, "token")
	for _, path := range []string{"/", "/runs/123", "/../../etc/passwd"} {
		resp, err := http.Get(c.url + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if !strings.Contains(string(body), "<title>page") {
			t.Errorf("%s: %d %s", path, resp.StatusCode, body)
		}
	}
}

func TestInterruptedRunsAreMarked(t *testing.T) {
	c := newClient(t, "")
	c.do("POST", "/api/v1/workflows", "application/yaml", hello, nil)
	wf, err := c.db.Workflow("hello")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.db.CreateRun(&store.Run{ID: "old", WorkflowID: "hello", Status: store.StatusRunning, Definition: wf.Definition}); err != nil {
		t.Fatal(err)
	}
	if n, err := c.db.FailInterrupted(); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if run := c.waitRun("old"); run.Status != store.StatusFailed || run.Tasks[0].Status != store.StatusCancelled {
		t.Errorf("%+v", run)
	}
}
