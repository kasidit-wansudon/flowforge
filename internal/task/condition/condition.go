// Package condition provides a conditional branching task handler for workflow execution.
package condition

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// ConditionConfig defines the configuration for a condition task.
type ConditionConfig struct {
	Expression string `json:"expression" yaml:"expression"`
	OnTrue     string `json:"on_true" yaml:"on_true"`
	OnFalse    string `json:"on_false" yaml:"on_false"`

	// Fill returns the value of a text with references like ${params.x}. It is called
	// after the expression was split, so that nothing in a value is read as part of it.
	Fill func(text string) (interface{}, error) `json:"-" yaml:"-"`
}

// ConditionResult represents the outcome of a condition evaluation.
type ConditionResult struct {
	Expression string `json:"expression"`
	Result     bool   `json:"result"`
	Branch     string `json:"branch"`
}

// ConditionHandler evaluates conditional expressions and determines branching.
type ConditionHandler struct{}

// NewConditionHandler creates a new ConditionHandler.
func NewConditionHandler() *ConditionHandler {
	return &ConditionHandler{}
}

// Evaluate evaluates the condition expression against the provided inputs
// and returns which branch to take.
func (h *ConditionHandler) Evaluate(_ context.Context, config ConditionConfig, inputs map[string]interface{}) (string, error) {
	if config.Expression == "" {
		return "", fmt.Errorf("expression is required")
	}

	result, err := evaluateExpression(config.Expression, inputs, config.Fill)
	if err != nil {
		return "", fmt.Errorf("failed to evaluate expression %q: %w", config.Expression, err)
	}

	if result {
		return config.OnTrue, nil
	}
	return config.OnFalse, nil
}

// EvaluateWithResult evaluates and returns a full ConditionResult.
func (h *ConditionHandler) EvaluateWithResult(_ context.Context, config ConditionConfig, inputs map[string]interface{}) (*ConditionResult, error) {
	if config.Expression == "" {
		return nil, fmt.Errorf("expression is required")
	}

	result, err := evaluateExpression(config.Expression, inputs, config.Fill)
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate expression %q: %w", config.Expression, err)
	}

	branch := config.OnFalse
	if result {
		branch = config.OnTrue
	}

	return &ConditionResult{
		Expression: config.Expression,
		Result:     result,
		Branch:     branch,
	}, nil
}

// evaluateExpression evaluates a simple expression against the provided inputs.
func evaluateExpression(expr string, inputs map[string]interface{}, fill func(string) (interface{}, error)) (bool, error) {
	e, err := parse(expr)
	if err != nil {
		return false, err
	}
	left, err := e.left.resolve(inputs, fill)
	if err != nil {
		return false, err
	}
	switch e.op {
	case "":
		return isTruthy(left), nil
	case "isEmpty":
		return evalIsEmpty(e.left, left), nil
	case "!isEmpty":
		return !evalIsEmpty(e.left, left), nil
	}
	right, err := e.right.resolve(inputs, fill)
	if err != nil {
		return false, err
	}

	switch e.op {
	case "contains":
		return strings.Contains(toString(left), toString(right)), nil
	case "==", "!=":
		return equal(e, left, right) == (e.op == "=="), nil
	}
	c := compare(left, right)
	switch e.op {
	case ">":
		return c > 0, nil
	case "<":
		return c < 0, nil
	case ">=":
		return c >= 0, nil
	default: // <=
		return c <= 0, nil
	}
}

// resolve returns the value of an operand: a literal, a field of the inputs, or what
// its references stand for.
func (o operand) resolve(inputs map[string]interface{}, fill func(string) (interface{}, error)) (interface{}, error) {
	if fill != nil && strings.Contains(o.text, "${") {
		value, err := fill(o.text)
		if err != nil {
			return nil, err
		}
		if o.quoted {
			return toString(value), nil
		}
		if root, _, _ := strings.Cut(o.text, "."); inputs[root] != nil {
			return lookupNested(toString(value), inputs), nil // tasks.${params.which}.exit_code
		}
		return value, nil
	}
	return o.literal(inputs), nil
}

func (o operand) literal(inputs map[string]interface{}) interface{} {
	if o.quoted {
		return o.text
	}
	switch strings.ToLower(o.text) {
	case "true":
		return true
	case "false":
		return false
	case "nil", "null":
		return nil
	}
	if _, ok := toNumber(o.text); ok {
		return json.Number(o.text)
	}

	// Look up in inputs, supporting dot-notation.
	return lookupNested(o.text, inputs)
}

// lookupNested resolves a dot-notation path in a nested map.
func lookupNested(path string, inputs map[string]interface{}) interface{} {
	parts := strings.Split(path, ".")
	var current interface{} = inputs

	for i, part := range parts {
		switch v := current.(type) {
		case map[string]interface{}:
			val, ok := v[part]
			if !ok {
				if i == 0 {
					return path // A bare word is a string literal.
				}
				return nil // params.approved without that param is empty, not true.
			}
			current = val
		case []interface{}:
			n, err := strconv.Atoi(part)
			if err != nil || n < 0 || n >= len(v) {
				return nil
			}
			current = v[n]
		default:
			return nil
		}
	}

	return current
}

// toString converts a value to its string representation.
func toString(v interface{}) string {
	if v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return val
	case bool:
		return strconv.FormatBool(val)
	case int:
		return strconv.Itoa(val)
	case int64:
		return strconv.FormatInt(val, 10)
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	case map[string]interface{}, []interface{}:
		data, _ := json.Marshal(val)
		return string(data)
	default:
		return fmt.Sprintf("%v", val)
	}
}

// toNumber returns the exact number that a value stands for. Long IDs differ only in
// digits that a float64 does not have.
func toNumber(v interface{}) (*big.Float, bool) {
	text := toString(v)
	switch v.(type) {
	case string, json.Number, int, int64, float64:
	default:
		return nil, false
	}
	if f, err := strconv.ParseFloat(text, 64); err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return nil, false // too large, or a word like "nan"
	}
	n, _, err := big.ParseFloat(text, 10, 512, big.ToNearestEven)
	return n, err == nil
}

// isTruthy returns whether a value is truthy.
func isTruthy(v interface{}) bool {
	if v == nil {
		return false
	}
	switch val := v.(type) {
	case bool:
		return val
	case string:
		return val != "" && strings.ToLower(val) != "false" && val != "0"
	case int:
		return val != 0
	case int64:
		return val != 0
	case float64:
		return val != 0
	case json.Number:
		n, ok := toNumber(val)
		return !ok || n.Sign() != 0
	default:
		return true
	}
}

// equal compares numbers by value and everything else as text. A text in quotes
// stays a text when it is compared with one: "1.10" is not "1.1".
func equal(e expression, left, right interface{}) bool {
	_, leftText := left.(string)
	_, rightText := right.(string)
	if leftText && rightText && (e.left.quoted || e.right.quoted) {
		return left == right
	}
	return compare(left, right) == 0
}

// compare orders two values: as numbers if both are, otherwise as texts.
func compare(left, right interface{}) int {
	ln, lok := toNumber(left)
	rn, rok := toNumber(right)
	if lok && rok {
		return ln.Cmp(rn)
	}
	return strings.Compare(toString(left), toString(right))
}

// evalIsEmpty checks if the value of an operand is empty.
func evalIsEmpty(o operand, val interface{}) bool {
	if val == nil {
		return true
	}

	switch v := val.(type) {
	case string:
		return v == "" || (!o.quoted && v == o.text) // the name itself means not found in inputs
	case []interface{}:
		return len(v) == 0
	case map[string]interface{}:
		return len(v) == 0
	default:
		return false
	}
}

// ParseConfig parses a generic config map into a ConditionConfig.
func ParseConfig(config map[string]any) (ConditionConfig, error) {
	data, err := json.Marshal(config)
	if err != nil {
		return ConditionConfig{}, fmt.Errorf("failed to marshal config: %w", err)
	}

	var cfg ConditionConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ConditionConfig{}, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	return cfg, nil
}
