package runner

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/kasidit-wansudon/flowforge/internal/exactjson"
	"github.com/kasidit-wansudon/flowforge/internal/task/condition"
	"github.com/kasidit-wansudon/flowforge/internal/task/delay"
	httptask "github.com/kasidit-wansudon/flowforge/internal/task/http"
	"github.com/kasidit-wansudon/flowforge/internal/task/script"
)

// call is what a handler knows about the task it runs.
type call struct {
	log    func(level, message string)
	mask   func(text string) string
	inputs map[string]any // for expressions
	fill   func(text string) (any, error)
}

type callKey struct{}

func callFrom(ctx context.Context) *call { return ctx.Value(callKey{}).(*call) }

// httpConfig applies the defaults of FlowForge and accepts a body written as YAML.
func httpConfig(config map[string]any) map[string]any {
	out := map[string]any{"method": "GET", "follow_redirects": true}
	for k, v := range config {
		out[k] = v
	}
	if body, ok := out["body"]; ok {
		out["body"] = asText(body)
	}
	return out
}

func runHTTP(ctx context.Context, config map[string]any) (any, error) {
	cfg, err := httptask.ParseConfig(httpConfig(config))
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		cfg.Timeout = max(time.Until(deadline), time.Millisecond)
	}
	res, err := httptask.NewHTTPTaskHandler().Execute(ctx, cfg)
	if err != nil {
		return nil, err
	}
	output := map[string]any{"status_code": res.StatusCode, "headers": res.Headers, "body": res.Body}
	addJSON(output, res.Body)
	if !res.Success {
		return output, errors.New(res.Error)
	}
	return output, nil
}

func runScript(ctx context.Context, config map[string]any) (any, error) {
	cfg, err := script.ParseConfig(config)
	if err != nil {
		return nil, err
	}
	if cfg.Language == "" {
		cfg.Language = "bash"
	}
	if deadline, ok := ctx.Deadline(); ok {
		cfg.Timeout = max(time.Until(deadline), time.Millisecond)
	}
	res, err := script.NewScriptTaskHandler().Execute(ctx, cfg)
	if err != nil {
		return nil, err
	}
	c := callFrom(ctx)
	// Masked before it is split: a secret can have several lines.
	for _, line := range lines(c.mask(res.Stdout)) {
		c.log("info", line)
	}
	for _, line := range lines(c.mask(res.Stderr)) {
		c.log("warn", line)
	}
	output := map[string]any{"exit_code": res.ExitCode, "stdout": strings.TrimRight(res.Stdout, "\n"), "stderr": strings.TrimRight(res.Stderr, "\n")}
	addJSON(output, res.Stdout)
	if !res.Success {
		return output, errors.New(res.Error)
	}
	return output, nil
}

func runCondition(ctx context.Context, config map[string]any) (any, error) {
	cfg, err := condition.ParseConfig(config)
	if err != nil {
		return nil, err
	}
	c := callFrom(ctx)
	cfg.Fill = c.fill
	res, err := condition.NewConditionHandler().EvaluateWithResult(ctx, cfg, c.inputs)
	if err != nil {
		return nil, err
	}
	return map[string]any{"result": res.Result, "branch": res.Branch}, nil
}

func runDelay(ctx context.Context, config map[string]any) (any, error) {
	cfg, err := delay.ParseConfig(config)
	if err != nil {
		return nil, err
	}
	res, err := delay.NewDelayHandler().Execute(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if !res.Completed {
		return nil, ctx.Err()
	}
	return map[string]any{"waited": res.ActualDelay.String()}, nil
}

// addJSON makes fields of a JSON answer available as ${tasks.id.json.field}.
func addJSON(output map[string]any, text string) {
	var value any
	text = strings.TrimSpace(text)
	if text != "" && (text[0] == '{' || text[0] == '[') && exactjson.Unmarshal([]byte(text), &value) == nil {
		output["json"] = value
	}
}

const maxLogLines = 1000

func lines(text string) []string {
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return nil
	}
	list := strings.Split(text, "\n")
	if len(list) > maxLogLines {
		list = append(list[:maxLogLines:maxLogLines], "... (more lines are in the output of the task)")
	}
	return list
}
