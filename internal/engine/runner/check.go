package runner

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kasidit-wansudon/flowforge/internal/engine/dag"
	"github.com/kasidit-wansudon/flowforge/internal/task/condition"
	"github.com/kasidit-wansudon/flowforge/internal/task/delay"
	httptask "github.com/kasidit-wansudon/flowforge/internal/task/http"
	"github.com/kasidit-wansudon/flowforge/internal/task/script"
	"github.com/kasidit-wansudon/flowforge/internal/workflow/definition"
	"github.com/kasidit-wansudon/flowforge/internal/workflow/trigger"
)

var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}$`)

// Prepare completes and checks a definition. A definition that passes can be run.
func Prepare(def *definition.WorkflowDefinition) error {
	def.Normalize()
	if _, err := definition.ToDAG(def); err != nil {
		return err
	}
	if !validID.MatchString(def.ID) {
		return fmt.Errorf("workflow ID %q may contain only letters, digits, - and _", def.ID)
	}
	if def.Timeout.Duration < 0 {
		return fmt.Errorf("workflow timeout must not be negative")
	}

	if err := trigger.Validate(def); err != nil {
		return err
	}

	graph, _ := definition.ToDAG(def)
	if on := def.OnFailure; on != nil {
		for _, id := range usedTasks(on.Webhook) {
			if _, ok := graph.Nodes[id]; !ok {
				return fmt.Errorf("on_failure.webhook uses the result of %q, there is no such task", id)
			}
		}
	}
	for _, t := range def.Tasks {
		if !validID.MatchString(t.ID) {
			return fmt.Errorf("task ID %q may contain only letters, digits, - and _", t.ID)
		}
		if t.Timeout.Duration < 0 {
			return fmt.Errorf("task %s: timeout must not be negative", t.ID)
		}
		if err := checkCondition(t.Condition); err != nil {
			return fmt.Errorf("task %s: %w", t.ID, err)
		}
		if err := checkConfig(t, graph); err != nil {
			return fmt.Errorf("task %s: %w", t.ID, err)
		}
		if err := checkUsedTasks(t, graph); err != nil {
			return fmt.Errorf("task %s: %w", t.ID, err)
		}
	}
	return nil
}

// checkUsedTasks refuses references to results that do not exist yet when the task runs.
func checkUsedTasks(t definition.TaskDefinition, graph *dag.DAG) error {
	used := append(usedTasks(t.Config), fieldTasks(t.Condition)...)
	if expression, ok := t.Config["expression"].(string); ok && t.Type == "condition" {
		used = append(used, fieldTasks(reference.ReplaceAllString(expression, "x"))...)
	}
	for _, id := range used {
		if _, ok := graph.Nodes[id]; !ok {
			return fmt.Errorf("it uses the result of %q, there is no such task", id)
		}
		if !runsBefore(graph, id, t.ID) {
			return fmt.Errorf("it uses the result of %q but does not wait for it: add it to depends_on", id)
		}
	}
	return nil
}

// usedTasks returns the tasks in the references of a configuration value.
func usedTasks(value any) (ids []string) {
	switch v := value.(type) {
	case string:
		for _, m := range reference.FindAllStringSubmatch(v, -1) {
			if m[1] == "tasks" {
				id, _, _ := strings.Cut(m[2], ".")
				ids = append(ids, id)
			}
		}
	case map[string]any:
		for _, item := range v {
			ids = append(ids, usedTasks(item)...)
		}
	case []any:
		for _, item := range v {
			ids = append(ids, usedTasks(item)...)
		}
	}
	return ids
}

// fieldTasks returns the tasks whose results an expression reads.
func fieldTasks(expression string) (ids []string) {
	for _, field := range condition.Fields(expression) {
		if path, ok := strings.CutPrefix(field, "tasks."); ok {
			id, _, _ := strings.Cut(path, ".")
			ids = append(ids, id)
		}
	}
	return ids
}

// runsBefore reports whether a task waits, directly or not, for another one.
func runsBefore(graph *dag.DAG, id, task string) bool {
	seen := map[string]bool{}
	next := graph.Nodes[task].DependsOn
	for len(next) > 0 {
		var further []string
		for _, dep := range next {
			if dep == id {
				return true
			}
			if !seen[dep] {
				seen[dep] = true
				further = append(further, graph.Nodes[dep].DependsOn...)
			}
		}
		next = further
	}
	return false
}

func checkCondition(expression string) error {
	if expression == "" {
		return nil
	}
	if m := reference.FindString(expression); m != "" {
		return fmt.Errorf("condition: write %s without ${}", m)
	}
	if err := condition.Check(expression); err != nil {
		return fmt.Errorf("condition: %w", err)
	}
	return nil
}

func checkConfig(t definition.TaskDefinition, graph *dag.DAG) error {
	if err := checkFields(t.Type, t.Config); err != nil {
		return err
	}
	switch t.Type {
	case "http":
		if url, _ := t.Config["url"].(string); url == "" {
			return fmt.Errorf("config.url is required")
		}
		cfg, err := httptask.ParseConfig(httpConfig(t.Config))
		if err != nil {
			return err
		}
		if !reference.MatchString(cfg.Method) {
			if err := httptask.CheckMethod(cfg.Method); err != nil {
				return err
			}
		}
		if cfg.Auth != nil && !reference.MatchString(cfg.Auth.Type) {
			return httptask.CheckAuth(cfg.Auth)
		}

	case "script":
		text, _ := t.Config["script"].(string)
		if strings.TrimSpace(text) == "" {
			return fmt.Errorf("config.script is required")
		}
		if m := reference.FindString(text); m != "" {
			return fmt.Errorf("%s cannot be used inside a script, because its value could contain commands: put it in config.env and read the variable", m)
		}
		cfg, err := script.ParseConfig(t.Config)
		if err != nil {
			return err
		}
		if cfg.Language != "" && !reference.MatchString(cfg.Language) {
			return script.CheckLanguage(cfg.Language)
		}

	case "condition":
		cfg, err := condition.ParseConfig(t.Config)
		if err != nil {
			return err
		}
		if cfg.Expression == "" {
			return fmt.Errorf("config.expression is required")
		}
		// References are replaced before the expression is read; any word stands for them.
		if err := condition.Check(reference.ReplaceAllString(cfg.Expression, "x")); err != nil {
			return fmt.Errorf("config.expression: %w", err)
		}
		dependents, err := graph.GetDependents(t.ID)
		if err != nil {
			return err
		}
		for _, branch := range []string{cfg.OnTrue, cfg.OnFalse} {
			if branch != "" && !containsNode(dependents, branch) {
				return fmt.Errorf("branch %q must be a task that depends on %s", branch, t.ID)
			}
		}

	case "delay":
		for _, field := range []string{"duration", "until"} {
			if text, _ := t.Config[field].(string); reference.MatchString(text) {
				return nil // known only when the task runs, and checked then
			}
		}
		cfg, err := delay.ParseConfig(t.Config)
		if err != nil {
			return err
		}
		if cfg.Duration <= 0 && cfg.Until == nil {
			return fmt.Errorf("config.duration (like 30s or 5m) or config.until is required")
		}
	}
	return nil
}

// fields lists what each task type reads from its config.
var fields = map[string]string{
	"http":      "url method headers body auth follow_redirects valid_status_codes max_response_size",
	"script":    "language script env work_dir",
	"condition": "expression on_true on_false",
	"delay":     "duration until",
}

func checkFields(taskType string, config map[string]any) error {
	known := strings.Fields(fields[taskType])
	for name := range config {
		found := false
		for _, k := range known {
			found = found || k == name
		}
		if !found {
			return fmt.Errorf("unknown field config.%s, a %s task has: %s", name, taskType, strings.Join(known, ", "))
		}
	}
	return nil
}

func containsNode(nodes []*dag.Node, id string) bool {
	for _, n := range nodes {
		if n.ID == id {
			return true
		}
	}
	return false
}

// defaultTaskTimeout ends tasks that would otherwise block a run for ever.
const defaultTaskTimeout = 5 * time.Minute
