// Package store keeps workflows, runs and logs in a SQLite database.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // database driver

	"github.com/kasidit-wansudon/flowforge/internal/exactjson"
	"github.com/kasidit-wansudon/flowforge/internal/workflow/definition"
)

var (
	// ErrNotFound is returned when there is no row with the given ID.
	ErrNotFound = errors.New("not found")
	// ErrExists is returned when a workflow with the ID exists already.
	ErrExists = errors.New("a workflow with this ID exists already")
	// ErrChanged is returned when an update is based on an old version.
	ErrChanged = errors.New("somebody else has changed this workflow in the meantime")
	// ErrInUse is returned when another process has opened the database.
	ErrInUse = errors.New("the database is used by another FlowForge server")
)

// Status of a run or a task.
type Status string

// Tasks can have every status, runs all except StatusSkipped.
const (
	StatusPending   Status = "pending"
	StatusRunning   Status = "running"
	StatusSuccess   Status = "success"
	StatusFailed    Status = "failed"
	StatusSkipped   Status = "skipped"
	StatusCancelled Status = "cancelled"
)

// Workflow is a stored definition. An inactive workflow ignores its triggers but
// can still be started by hand.
type Workflow struct {
	ID          string                         `json:"id"`
	Name        string                         `json:"name"`
	Description string                         `json:"description"`
	Version     int                            `json:"version"`
	Status      string                         `json:"status"` // active or inactive
	TaskCount   int                            `json:"task_count"`
	CreatedAt   time.Time                      `json:"created_at"`
	UpdatedAt   time.Time                      `json:"updated_at"`
	Definition  *definition.WorkflowDefinition `json:"definition,omitempty"`
}

// Run is one execution of a workflow. It keeps the definition it was started with.
type Run struct {
	ID              string                         `json:"id"`
	WorkflowID      string                         `json:"workflow_id"`
	WorkflowName    string                         `json:"workflow_name"`
	WorkflowVersion int                            `json:"workflow_version"`
	Status          Status                         `json:"status"`
	Trigger         string                         `json:"trigger"`
	Params          map[string]any                 `json:"params"`
	Error           string                         `json:"error,omitempty"`
	StartedAt       time.Time                      `json:"started_at"`
	EndedAt         *time.Time                     `json:"ended_at,omitempty"`
	Tasks           []Task                         `json:"tasks"`
	Definition      *definition.WorkflowDefinition `json:"definition,omitempty"`
}

// Task is the state of one task in a run.
type Task struct {
	ID        string          `json:"id"`
	Status    Status          `json:"status"`
	Attempt   int             `json:"attempt"`
	Output    json.RawMessage `json:"output,omitempty"`
	Error     string          `json:"error,omitempty"`
	StartedAt *time.Time      `json:"started_at,omitempty"`
	EndedAt   *time.Time      `json:"ended_at,omitempty"`
}

// LogEntry is one line of the log of a run.
type LogEntry struct {
	Seq       int64     `json:"seq"`
	Timestamp time.Time `json:"timestamp"`
	Level     string    `json:"level"`
	TaskID    string    `json:"task_id,omitempty"`
	Message   string    `json:"message"`
}

const schema = `
CREATE TABLE IF NOT EXISTS workflows (
	id          TEXT PRIMARY KEY,
	name        TEXT NOT NULL,
	description TEXT NOT NULL,
	version     INTEGER NOT NULL,
	status      TEXT NOT NULL,
	task_count  INTEGER NOT NULL,
	definition  TEXT NOT NULL,
	created_at  TIMESTAMP NOT NULL,
	updated_at  TIMESTAMP NOT NULL
);
CREATE TABLE IF NOT EXISTS runs (
	id               TEXT PRIMARY KEY,
	workflow_id      TEXT NOT NULL,
	workflow_name    TEXT NOT NULL,
	workflow_version INTEGER NOT NULL,
	status           TEXT NOT NULL,
	trigger          TEXT NOT NULL,
	params           TEXT NOT NULL,
	error            TEXT NOT NULL DEFAULT '',
	definition       TEXT NOT NULL,
	started_at       TIMESTAMP NOT NULL,
	ended_at         TIMESTAMP
);
CREATE INDEX IF NOT EXISTS runs_workflow ON runs(workflow_id, started_at);
CREATE INDEX IF NOT EXISTS runs_started ON runs(started_at);
CREATE TABLE IF NOT EXISTS tasks (
	run_id     TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
	position   INTEGER NOT NULL,
	id         TEXT NOT NULL,
	status     TEXT NOT NULL,
	attempt    INTEGER NOT NULL DEFAULT 0,
	output     TEXT,
	error      TEXT NOT NULL DEFAULT '',
	started_at TIMESTAMP,
	ended_at   TIMESTAMP,
	PRIMARY KEY (run_id, id)
);
CREATE TABLE IF NOT EXISTS logs (
	seq       INTEGER PRIMARY KEY AUTOINCREMENT,
	run_id    TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
	timestamp TIMESTAMP NOT NULL,
	level     TEXT NOT NULL,
	task_id   TEXT NOT NULL,
	message   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS logs_run ON logs(run_id, seq);
`

// Store is the database. All methods are safe for concurrent use.
type Store struct {
	db   *sql.DB
	lock *os.File // nil in memory
}

// Memory is the path of a database that disappears with the process.
const Memory = ":memory:"

// Open opens the database file, creating it and its folder when missing.
func Open(path string) (_ *Store, err error) {
	s := &Store{}
	defer func() {
		if err != nil {
			_ = s.Close()
		}
	}()
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	if path != Memory {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		if s.lock, err = lock(path + ".lock"); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		dsn += "&_pragma=journal_mode(WAL)"
	}
	if s.db, err = sql.Open("sqlite", dsn); err != nil {
		return nil, err
	}
	// SQLite has one writer; an in-memory database exists once per connection.
	s.db.SetMaxOpenConns(1)
	if _, err := s.db.Exec(schema); err != nil {
		return nil, fmt.Errorf("create tables: %w", err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error {
	var err error
	if s.db != nil {
		err = s.db.Close()
	}
	if s.lock != nil {
		_ = s.lock.Close() // last, it lets another server in
	}
	return err
}

func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// --- Workflows ---

const workflowColumns = `id, name, description, version, status, task_count, created_at, updated_at`

func scanWorkflow(row interface{ Scan(...any) error }, extra ...any) (*Workflow, error) {
	w := &Workflow{}
	err := row.Scan(append([]any{&w.ID, &w.Name, &w.Description, &w.Version, &w.Status, &w.TaskCount, &w.CreatedAt, &w.UpdatedAt}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return w, err
}

// CreateWorkflow stores a new workflow as version 1.
func (s *Store) CreateWorkflow(def *definition.WorkflowDefinition) (*Workflow, error) {
	def.Version = 1
	data, err := json.Marshal(def)
	if err != nil {
		return nil, err
	}
	t := now()
	res, err := s.db.Exec(`INSERT INTO workflows (`+workflowColumns+`, definition)
		VALUES (?, ?, ?, 1, 'active', ?, ?, ?, ?) ON CONFLICT (id) DO NOTHING`,
		def.ID, def.Name, def.Description, len(def.Tasks), t, t, string(data))
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, ErrExists
	}
	return s.Workflow(def.ID)
}

// UpdateWorkflow replaces the definition of a workflow and counts its version up. With
// a base other than 0 it does so only if that is still the current version.
func (s *Store) UpdateWorkflow(def *definition.WorkflowDefinition, base int) (*Workflow, error) {
	// One transaction, so that no version is given out twice.
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var current int
	if err := tx.QueryRow(`SELECT version FROM workflows WHERE id = ?`, def.ID).Scan(&current); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	if base != 0 && base != current {
		return nil, fmt.Errorf("%w: version %d is stored, yours is based on version %d", ErrChanged, current, base)
	}
	def.Version = current + 1
	data, err := json.Marshal(def)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE workflows SET name = ?, description = ?, version = ?, task_count = ?,
		updated_at = ?, definition = ? WHERE id = ?`,
		def.Name, def.Description, def.Version, len(def.Tasks), now(), string(data), def.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Workflow(def.ID)
}

// SetWorkflowStatus switches the triggers of a workflow on or off.
func (s *Store) SetWorkflowStatus(id, status string) (*Workflow, error) {
	if _, err := s.db.Exec(`UPDATE workflows SET status = ? WHERE id = ?`, status, id); err != nil {
		return nil, err
	}
	return s.Workflow(id)
}

// Workflow returns a workflow with its definition.
func (s *Store) Workflow(id string) (*Workflow, error) {
	var data string
	w, err := scanWorkflow(s.db.QueryRow(`SELECT `+workflowColumns+`, definition FROM workflows WHERE id = ?`, id), &data)
	if err != nil {
		return nil, err
	}
	return w, exactjson.Unmarshal([]byte(data), &w.Definition)
}

// Workflows returns one page of workflows without definitions, and the number of
// all that match. Empty filters match everything.
func (s *Store) Workflows(search, status string, limit, offset int) ([]*Workflow, int, error) {
	const where = ` FROM workflows WHERE (?1 = '' OR instr(lower(name || ' ' || id || ' ' || description), lower(?1)) > 0) AND (?2 = '' OR status = ?2)`
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*)`+where, search, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT `+workflowColumns+where+` ORDER BY name, id LIMIT ?3 OFFSET ?4`, search, status, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	list := []*Workflow{}
	for rows.Next() {
		w, err := scanWorkflow(rows)
		if err != nil {
			return nil, 0, err
		}
		list = append(list, w)
	}
	return list, total, rows.Err()
}

// ActiveDefinitions returns the definitions whose triggers are switched on.
func (s *Store) ActiveDefinitions() ([]*definition.WorkflowDefinition, error) {
	rows, err := s.db.Query(`SELECT definition FROM workflows WHERE status = 'active' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var defs []*definition.WorkflowDefinition
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		def := &definition.WorkflowDefinition{}
		if err := exactjson.Unmarshal([]byte(data), def); err != nil {
			return nil, err
		}
		defs = append(defs, def)
	}
	return defs, rows.Err()
}

// DeleteWorkflow removes a workflow. Its runs stay.
func (s *Store) DeleteWorkflow(id string) error {
	res, err := s.db.Exec(`DELETE FROM workflows WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return ErrNotFound
}

// --- Runs ---

// CreateRun stores a new run with all its tasks as pending.
func (s *Store) CreateRun(r *Run) error {
	r.StartedAt = now()
	params, err := json.Marshal(r.Params)
	if err != nil {
		return err
	}
	def, err := json.Marshal(r.Definition)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO runs (id, workflow_id, workflow_name, workflow_version, status, trigger, params, definition, started_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.WorkflowID, r.WorkflowName, r.WorkflowVersion, r.Status, r.Trigger, string(params), string(def), r.StartedAt); err != nil {
		return err
	}
	for i, t := range r.Definition.Tasks {
		if _, err := tx.Exec(`INSERT INTO tasks (run_id, position, id, status) VALUES (?, ?, ?, 'pending')`, r.ID, i, t.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// StartTask marks a task as running.
func (s *Store) StartTask(runID, taskID string) error {
	_, err := s.db.Exec(`UPDATE tasks SET status = 'running', started_at = ? WHERE run_id = ? AND id = ?`, now(), runID, taskID)
	return err
}

// EndTask stores the result of a task.
func (s *Store) EndTask(runID string, t Task) error {
	var output any
	if t.Output != nil {
		output = string(t.Output)
	}
	_, err := s.db.Exec(`UPDATE tasks SET status = ?, attempt = ?, output = ?, error = ?, ended_at = ? WHERE run_id = ? AND id = ?`,
		t.Status, t.Attempt, output, t.Error, now(), runID, t.ID)
	return err
}

// EndRun stores the result of a run.
func (s *Store) EndRun(runID string, status Status, message string) error {
	_, err := s.db.Exec(`UPDATE runs SET status = ?, error = ?, ended_at = ? WHERE id = ?`, status, message, now(), runID)
	return err
}

// FailInterrupted marks runs as failed that a stopped server left behind.
func (s *Store) FailInterrupted() (int64, error) {
	t := now()
	if _, err := s.db.Exec(`UPDATE tasks SET status = 'cancelled', ended_at = ? WHERE status IN ('pending', 'running')`, t); err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`UPDATE runs SET status = 'failed', error = 'the server stopped during this run', ended_at = ? WHERE status = 'running'`, t)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

const runColumns = `id, workflow_id, workflow_name, workflow_version, status, trigger, params, error, started_at, ended_at`

func scanRun(row interface{ Scan(...any) error }, extra ...any) (*Run, error) {
	r := &Run{}
	var params string
	err := row.Scan(append([]any{&r.ID, &r.WorkflowID, &r.WorkflowName, &r.WorkflowVersion, &r.Status, &r.Trigger, &params, &r.Error, &r.StartedAt, &r.EndedAt}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r, exactjson.Unmarshal([]byte(params), &r.Params)
}

// Run returns a run with its tasks and definition.
func (s *Store) Run(id string) (*Run, error) {
	var def string
	r, err := scanRun(s.db.QueryRow(`SELECT `+runColumns+`, definition FROM runs WHERE id = ?`, id), &def)
	if err != nil {
		return nil, err
	}
	if err := exactjson.Unmarshal([]byte(def), &r.Definition); err != nil {
		return nil, err
	}
	return r, s.loadTasks(r, true)
}

func (s *Store) loadTasks(r *Run, withOutput bool) error {
	rows, err := s.db.Query(`SELECT id, status, attempt, CASE WHEN ? THEN output END, error, started_at, ended_at
		FROM tasks WHERE run_id = ? ORDER BY position`, withOutput, r.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	r.Tasks = []Task{}
	for rows.Next() {
		var t Task
		var output sql.NullString
		if err := rows.Scan(&t.ID, &t.Status, &t.Attempt, &output, &t.Error, &t.StartedAt, &t.EndedAt); err != nil {
			return err
		}
		if output.Valid {
			t.Output = json.RawMessage(output.String)
		}
		r.Tasks = append(r.Tasks, t)
	}
	return rows.Err()
}

// Runs returns one page of runs, newest first, and the number of all that match.
func (s *Store) Runs(workflowID, status string, limit, offset int) ([]*Run, int, error) {
	const where = ` FROM runs WHERE (?1 = '' OR workflow_id = ?1) AND (?2 = '' OR status = ?2)`
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*)`+where, workflowID, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	list, err := s.queryRuns(`SELECT `+runColumns+where+` ORDER BY started_at DESC, rowid DESC LIMIT ?3 OFFSET ?4`, workflowID, status, limit, offset)
	return list, total, err
}

func (s *Store) queryRuns(query string, args ...any) ([]*Run, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	list := []*Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		list = append(list, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, r := range list { // after closing the rows: there is one connection
		if err := s.loadTasks(r, false); err != nil {
			return nil, err
		}
	}
	return list, rows.Err()
}

// --- Logs ---

// Log adds a line to the log of a run and returns it.
func (s *Store) Log(runID, level, taskID, message string) (LogEntry, error) {
	e := LogEntry{Timestamp: now(), Level: level, TaskID: taskID, Message: message}
	res, err := s.db.Exec(`INSERT INTO logs (run_id, timestamp, level, task_id, message) VALUES (?, ?, ?, ?, ?)`,
		runID, e.Timestamp, level, taskID, message)
	if err != nil {
		return e, err
	}
	e.Seq, err = res.LastInsertId()
	return e, err
}

// Logs returns up to limit lines after the given number.
func (s *Store) Logs(runID string, after int64, limit int) ([]LogEntry, error) {
	rows, err := s.db.Query(`SELECT seq, timestamp, level, task_id, message FROM logs WHERE run_id = ? AND seq > ? ORDER BY seq LIMIT ?`, runID, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []LogEntry{}
	for rows.Next() {
		var e LogEntry
		if err := rows.Scan(&e.Seq, &e.Timestamp, &e.Level, &e.TaskID, &e.Message); err != nil {
			return nil, err
		}
		list = append(list, e)
	}
	return list, rows.Err()
}

// --- Dashboard ---

// Hour counts the runs that started in one hour.
type Hour struct {
	Time    time.Time `json:"time"`
	Success int       `json:"success"`
	Failed  int       `json:"failed"`
	Other   int       `json:"other"`
}

// Stats is the content of the dashboard. Everything but the totals of workflows and
// active runs is about the last 24 hours.
type Stats struct {
	Workflows     int            `json:"workflows"`
	ActiveRuns    int            `json:"active_runs"`
	SuccessRate   *float64       `json:"success_rate"`    // percent of ended runs, null without any
	AvgDurationMs *float64       `json:"avg_duration_ms"` // null without any ended run
	ByStatus      map[Status]int `json:"by_status"`
	Hours         []Hour         `json:"hours"`
	RecentRuns    []*Run         `json:"recent_runs"`
}

// Stats collects the numbers of the dashboard.
func (s *Store) Stats() (*Stats, error) {
	st := &Stats{ByStatus: map[Status]int{}}
	if err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM workflows), (SELECT COUNT(*) FROM runs WHERE status = 'running')`).
		Scan(&st.Workflows, &st.ActiveRuns); err != nil {
		return nil, err
	}

	current := time.Now().UTC().Truncate(time.Hour)
	first := current.Add(-23 * time.Hour)
	for i := range 24 {
		st.Hours = append(st.Hours, Hour{Time: first.Add(time.Duration(i) * time.Hour)})
	}

	rows, err := s.db.Query(`SELECT status, started_at, ended_at FROM runs WHERE started_at >= ?`, first)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ended int
	var total time.Duration
	for rows.Next() {
		var status Status
		var started time.Time
		var end *time.Time
		if err := rows.Scan(&status, &started, &end); err != nil {
			return nil, err
		}
		st.ByStatus[status]++
		if end != nil {
			ended++
			total += end.Sub(started)
		}
		if i := int(started.Sub(first) / time.Hour); i >= 0 && i < len(st.Hours) {
			switch status {
			case StatusSuccess:
				st.Hours[i].Success++
			case StatusFailed:
				st.Hours[i].Failed++
			default:
				st.Hours[i].Other++
			}
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if ended > 0 {
		rate := 100 * float64(st.ByStatus[StatusSuccess]) / float64(ended)
		avg := float64(total.Milliseconds()) / float64(ended)
		st.SuccessRate, st.AvgDurationMs = &rate, &avg
	}
	st.RecentRuns, _, err = s.Runs("", "", 8, 0)
	return st, err
}
