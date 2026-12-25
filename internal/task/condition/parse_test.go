package condition

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestExpressionsMeanWhatTheySay(t *testing.T) {
	inputs := map[string]any{"params": map[string]any{
		"text": "xxa>byy", "url": "https://a.b/?a>=1", "op": "a != b", "page": "<b>hi</b>", "word": "nan",
		"version": "1.1", "id": "12345678901234567890", "number": json.Number("12345678901234567890"), "zero": json.Number("0"),
		"city": "New York", "n": json.Number("5"), "list": []any{map[string]any{"id": json.Number("7")}, "b"},
	}}
	for expr, want := range map[string]bool{
		// operators inside quotes are text
		`params.text contains "a>b"`:        true,
		`params.url == "https://a.b/?a>=1"`: true,
		`params.op != "x"`:                  true,
		`params.op != 'a != b'`:             false,
		`params.page contains "<b>"`:        true,
		`params.page contains '<'`:          true,
		`"a contains b" == "a"`:             false,
		`params.n=="5"`:                     true,
		// a text in quotes is compared as text, numbers by value and exactly
		`params.version == "1.10"`:                false,
		`params.version == 1.10`:                  true,
		`params.id == "12345678901234567891"`:     false,
		`params.id == 12345678901234567891`:       false,
		`params.number == 12345678901234567891`:   false,
		`params.number < 12345678901234567891`:    true,
		`params.number == "12345678901234567890"`: true,
		`params.n == 5.0`:                         true,
		`params.word == nan`:                      true,
		`params.n >= 1e-999999999`:                true,
		`params.zero`:                             false,
		`params.n`:                                true,
		`params.city == New York`:                 true,
		`params.missing isEmpty`:                  true,
		`params.city !isEmpty`:                    true,
		`params.city.isEmpty`:                     false,
		`params.city contains "isEmpty"`:          false,
		"params.n\n  > 4":                         true,
		`params.missing == ""`:                    true,
		`params.list.0.id == 7`:                   true,
		`params.list.2 isEmpty`:                   true,
		`params.list contains "b"`:                true,
	} {
		res, err := NewConditionHandler().EvaluateWithResult(context.Background(), ConditionConfig{Expression: expr}, inputs)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
		} else if res.Result != want {
			t.Errorf("%s: %v", expr, res.Result)
		}
	}
}

func TestUnreadableExpressionsAreRefused(t *testing.T) {
	for expr, reason := range map[string]string{
		`params.x == '`:                          "not closed",
		`params.x == "`:                          "not closed",
		`params.x == "a`:                         "not closed",
		`params.env == prod and params.n == 1`:   `no "and"`,
		`params.env == "prod" and params.n == 1`: "too much",
		`params.a or params.b`:                   `no "or"`,
		`params.a && params.b`:                   `no "&&"`,
		`params.a == b isEmpty`:                  "single value",
		`1 < params.n < 5`:                       "too much",
		`params.x == "a" "b"`:                    "too much",
		`"a" "b"`:                                "expected an operator",
		`params.x ==`:                            "missing",
		`== 5`:                                   "missing",
		`params.n = 5`:                           "compared with ==",
		`params.n === 5`:                         "unknown operator",
		`params.n => 5`:                          "unknown operator",
		`!params.approved`:                       `no "not"`,
		`not params.approved`:                    `no "not"`,
	} {
		err := Check(expr)
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: %v", expr, err)
		}
		if _, err := evaluateExpression(expr, nil, nil); err == nil {
			t.Errorf("%s was evaluated", expr)
		}
	}
}

func FuzzEvaluate(f *testing.F) {
	f.Add(`params.x contains "<b>"`)
	f.Add(`'`)
	f.Fuzz(func(_ *testing.T, expr string) {
		_, _ = evaluateExpression(expr, map[string]any{"params": map[string]any{"x": "y"}}, nil)
	})
}
