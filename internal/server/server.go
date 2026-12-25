// Package server is the HTTP interface: the REST API, the webhooks and the files of
// the web page.
package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kasidit-wansudon/flowforge/internal/engine/runner"
	"github.com/kasidit-wansudon/flowforge/internal/exactjson"
	"github.com/kasidit-wansudon/flowforge/internal/store"
	"github.com/kasidit-wansudon/flowforge/internal/workflow/definition"
	"github.com/kasidit-wansudon/flowforge/internal/workflow/trigger"
)

const maxBody = 1 << 20

// Server serves the API.
type Server struct {
	store    *store.Store
	runner   *runner.Runner
	triggers *trigger.Manager
	token    string
	uiDir    string
	version  string

	// changing holds the store and the triggers together: without it two requests at
	// the same time could take the same webhook address.
	changing sync.Mutex
}

// Options configures a Server.
type Options struct {
	Store   *store.Store
	Runner  *runner.Runner
	Secrets runner.SecretSource
	// Token is required from every API client. Without one the server answers only
	// requests from the same computer.
	Token   string
	UIDir   string
	Version string
}

// New creates a Server and loads the triggers of all active workflows.
func New(opts Options) (*Server, error) {
	s := &Server{store: opts.Store, runner: opts.Runner, token: opts.Token, uiDir: opts.UIDir, version: opts.Version}
	if opts.Secrets == nil {
		opts.Secrets = runner.EnvSecrets
	}
	s.triggers = trigger.NewManager(func(def *definition.WorkflowDefinition, source string, params map[string]any) error {
		_, err := s.runner.Start(def, source, params)
		return err
	}, opts.Secrets)

	defs, err := s.store.ActiveDefinitions()
	if err != nil {
		return nil, err
	}
	for _, def := range defs {
		s.triggers.Set(def)
	}
	return s, nil
}

// StartTriggers starts the schedules.
func (s *Server) StartTriggers() { s.triggers.Run() }

// StopTriggers ends the schedules.
func (s *Server) StopTriggers() { s.triggers.Stop() }

// Handler returns all routes.
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/workflows", s.listWorkflows)
	api.HandleFunc("POST /api/v1/workflows", s.createWorkflow)
	api.HandleFunc("GET /api/v1/workflows/{id}", s.getWorkflow)
	api.HandleFunc("PUT /api/v1/workflows/{id}", s.updateWorkflow)
	api.HandleFunc("PUT /api/v1/workflows/{id}/status", s.setStatus)
	api.HandleFunc("DELETE /api/v1/workflows/{id}", s.deleteWorkflow)
	api.HandleFunc("POST /api/v1/workflows/{id}/trigger", s.triggerWorkflow)
	api.HandleFunc("GET /api/v1/runs", s.listRuns)
	api.HandleFunc("GET /api/v1/runs/{id}", s.getRun)
	api.HandleFunc("POST /api/v1/runs/{id}/cancel", s.cancelRun)
	api.HandleFunc("POST /api/v1/runs/{id}/retry", s.retryRun)
	api.HandleFunc("GET /api/v1/runs/{id}/logs", s.getLogs)
	api.HandleFunc("GET /api/v1/stats", s.stats)

	mux := http.NewServeMux()
	mux.Handle("/api/v1/", s.authenticate(api))
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]any{"status": "ok", "version": s.version, "token_required": s.token != ""})
	})
	mux.HandleFunc("POST /hooks/", s.webhook)
	mux.HandleFunc("/", s.ui)
	return logRequests(mux)
}

// authenticate checks the token. Without a configured token it protects the server
// against pages in the browser of the same computer: such a page can send requests to
// localhost, and a workflow may contain any script.
func (s *Server) authenticate(next http.Handler) http.Handler {
	foreign := http.NewCrossOriginProtection()
	guarded := foreign.Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.token == "" {
			if !local(r) {
				fail(w, http.StatusForbidden, "set FLOWFORGE_TOKEN to use the API from another computer")
				return
			}
			guarded.ServeHTTP(w, r)
			return
		}
		given, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(given), []byte(s.token)) != 1 {
			fail(w, http.StatusUnauthorized, "wrong or missing token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// local reports whether a request comes from this computer and names it as such. The
// second part stops DNS names of attackers that point to 127.0.0.1.
func local(r *http.Request) bool {
	client, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(client).IsLoopback() {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

// ui serves the built page. Unknown addresses belong to its router.
func (s *Server) ui(w http.ResponseWriter, r *http.Request) {
	index := filepath.Join(s.uiDir, "index.html")
	if _, err := os.Stat(index); s.uiDir == "" || err != nil {
		fail(w, http.StatusNotFound, "not found (the web page is not built: npm run build in frontend/)")
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	file := filepath.Join(s.uiDir, filepath.FromSlash(path.Clean("/"+r.URL.Path)))
	if info, err := os.Stat(file); err == nil && !info.IsDir() {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeFile(w, r, file)
		return
	}
	http.ServeFile(w, r, index)
}

// --- Workflows ---

func (s *Server) listWorkflows(w http.ResponseWriter, r *http.Request) {
	page, size := paging(r)
	list, total, err := s.store.Workflows(r.FormValue("search"), r.FormValue("status"), size, (page-1)*size)
	replyPage(w, list, total, page, size, err)
}

func (s *Server) getWorkflow(w http.ResponseWriter, r *http.Request) {
	wf, err := s.store.Workflow(r.PathValue("id"))
	replyOr(w, http.StatusOK, wf, err)
}

// readDefinition reads a workflow from a YAML or JSON body and answers with 400 if it
// cannot be run.
func (s *Server) readDefinition(w http.ResponseWriter, r *http.Request, id string) *definition.WorkflowDefinition {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	format := map[string]string{"application/json": "json", "application/yaml": "yaml", "application/x-yaml": "yaml"}[kind]
	if format == "" {
		fail(w, http.StatusUnsupportedMediaType, "send the workflow as application/yaml or application/json")
		return nil
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "the workflow is too large")
		return nil
	}
	def, err := definition.Parse(data, format)
	if err == nil {
		if id != "" {
			def.ID = id
		}
		def.Version = 0 // counted by the store
		err = runner.Prepare(def)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return nil
	}
	return def
}

func (s *Server) createWorkflow(w http.ResponseWriter, r *http.Request) {
	def := s.readDefinition(w, r, "")
	if def == nil {
		return
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	if err := s.triggers.Check(def); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	wf, err := s.store.CreateWorkflow(def)
	if err == nil {
		s.triggers.Set(wf.Definition)
	}
	replyOr(w, http.StatusCreated, wf, err)
}

// updateWorkflow replaces a definition. With If-Match: <version> it does not overwrite
// what somebody else has saved after that version.
func (s *Server) updateWorkflow(w http.ResponseWriter, r *http.Request) {
	base := 0
	if match := r.Header.Get("If-Match"); match != "" {
		var err error
		if base, err = strconv.Atoi(strings.Trim(match, `"`)); err != nil || base < 1 {
			fail(w, http.StatusBadRequest, "If-Match must be the version that was changed, like 3")
			return
		}
	}
	def := s.readDefinition(w, r, r.PathValue("id"))
	if def == nil {
		return
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	if err := s.triggers.Check(def); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	wf, err := s.store.UpdateWorkflow(def, base)
	if err == nil && wf.Status == "active" {
		s.triggers.Set(wf.Definition)
	}
	replyOr(w, http.StatusOK, wf, err)
}

func (s *Server) setStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status string `json:"status"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Status != "active" && req.Status != "inactive" {
		fail(w, http.StatusBadRequest, "status must be active or inactive")
		return
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	wf, err := s.store.Workflow(r.PathValue("id"))
	if err == nil && req.Status == "active" {
		// Its webhook path may have been taken while it was inactive.
		if err := s.triggers.Check(wf.Definition); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
	}
	if err == nil {
		wf, err = s.store.SetWorkflowStatus(wf.ID, req.Status)
	}
	if err == nil {
		if req.Status == "active" {
			s.triggers.Set(wf.Definition)
		} else {
			s.triggers.Remove(wf.ID)
		}
	}
	replyOr(w, http.StatusOK, wf, err)
}

func (s *Server) deleteWorkflow(w http.ResponseWriter, r *http.Request) {
	s.changing.Lock()
	defer s.changing.Unlock()
	err := s.store.DeleteWorkflow(r.PathValue("id"))
	if err != nil {
		replyOr(w, 0, nil, err)
		return
	}
	s.triggers.Remove(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) triggerWorkflow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Params map[string]any `json:"params"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	wf, err := s.store.Workflow(r.PathValue("id"))
	if err != nil {
		replyOr(w, 0, nil, err)
		return
	}
	s.startRun(w, wf.Definition, "manual", req.Params)
}

func (s *Server) startRun(w http.ResponseWriter, def *definition.WorkflowDefinition, source string, params map[string]any) {
	run, err := s.runner.Start(def, source, params)
	if err != nil {
		replyOr(w, 0, nil, err)
		return
	}
	reply(w, http.StatusAccepted, map[string]string{"run_id": run.ID})
}

func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "the body is too large")
		return
	}
	def, err := s.triggers.Hook(strings.TrimPrefix(r.URL.Path, "/hooks"), r.Header, body)
	if err != nil {
		status := http.StatusNotFound
		if errors.Is(err, trigger.ErrBadSecret) {
			status = http.StatusUnauthorized
		}
		fail(w, status, err.Error())
		return
	}
	params := map[string]any{}
	if len(body) > 0 {
		if err := exactjson.Unmarshal(body, &params); err != nil {
			fail(w, http.StatusBadRequest, "the body must be a JSON object")
			return
		}
	}
	s.startRun(w, def, "webhook", params)
}

// --- Runs ---

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	page, size := paging(r)
	list, total, err := s.store.Runs(r.FormValue("workflow_id"), r.FormValue("status"), size, (page-1)*size)
	replyPage(w, list, total, page, size, err)
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.store.Run(r.PathValue("id"))
	replyOr(w, http.StatusOK, run, err)
}

func (s *Server) cancelRun(w http.ResponseWriter, r *http.Request) {
	if _, err := s.store.Run(r.PathValue("id")); err != nil {
		replyOr(w, 0, nil, err)
		return
	}
	err := s.runner.Cancel(r.PathValue("id"))
	replyOr(w, http.StatusAccepted, map[string]string{"status": "cancelling"}, err)
}

// retryRun starts the workflow again with the parameters of an old run, in its
// current version if it still exists.
func (s *Server) retryRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.store.Run(r.PathValue("id"))
	if err != nil {
		replyOr(w, 0, nil, err)
		return
	}
	if run.Status == store.StatusRunning {
		fail(w, http.StatusConflict, "this run is still active")
		return
	}
	def := run.Definition
	switch wf, err := s.store.Workflow(run.WorkflowID); {
	case err == nil:
		def = wf.Definition
	case !errors.Is(err, store.ErrNotFound):
		replyOr(w, 0, nil, err)
		return
	}
	s.startRun(w, def, "retry", run.Params)
}

func (s *Server) getLogs(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.FormValue("after"), 10, 64)
	logs, err := s.store.Logs(r.PathValue("id"), after, 5000)
	replyOr(w, http.StatusOK, logs, err)
}

func (s *Server) stats(w http.ResponseWriter, _ *http.Request) {
	stats, err := s.store.Stats()
	replyOr(w, http.StatusOK, stats, err)
}

// --- Helpers ---

func paging(r *http.Request) (page, size int) {
	page, _ = strconv.Atoi(r.FormValue("page"))
	size, _ = strconv.Atoi(r.FormValue("page_size"))
	if size < 1 || size > 100 {
		size = 20
	}
	return min(max(page, 1), 1_000_000), size
}

// readJSON reads a JSON body; an empty one leaves v as it is.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.UseNumber() // parameters must arrive as they were sent
	err := dec.Decode(v)
	if err != nil && !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func reply(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		slog.Error("cannot write the answer", "err", err)
		status, data = http.StatusInternalServerError, []byte(`{"error":"internal error"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}

func fail(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"error": message})
}

// replyOr answers with v, or with the status that fits the error.
func replyOr(w http.ResponseWriter, status int, v any, err error) {
	switch {
	case err == nil:
		reply(w, status, v)
	case errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrExists), errors.Is(err, runner.ErrNotRunning):
		fail(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrChanged):
		fail(w, http.StatusPreconditionFailed, err.Error())
	case errors.Is(err, runner.ErrStopping):
		fail(w, http.StatusServiceUnavailable, err.Error())
	default:
		slog.Error("request failed", "err", err)
		fail(w, http.StatusInternalServerError, "internal error")
	}
}

func replyPage[T any](w http.ResponseWriter, list []T, total, page, size int, err error) {
	replyOr(w, http.StatusOK, map[string]any{"data": list, "total": total, "page": page, "page_size": size}, err)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if r.Method != http.MethodGet || sw.status >= 400 {
			slog.Info("request", "method", r.Method, "path", (&url.URL{Path: r.URL.Path}).String(), "status", sw.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

// CheckAddress refuses to listen for other computers without a token.
func CheckAddress(addr, token string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid address %q: %w", addr, err)
	}
	if token == "" && host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return fmt.Errorf("refusing to listen on %q without FLOWFORGE_TOKEN: everyone who reaches this address could run commands on this computer", addr)
	}
	return nil
}
