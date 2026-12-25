package runner

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/kasidit-wansudon/flowforge/internal/task/script"
)

// reference matches ${params.x}, ${tasks.id.field}, ${run.id} and ${secrets.NAME}.
// Everything else that looks similar, like ${HOME}, is left alone.
var reference = regexp.MustCompile(`\$\{(params|tasks|run|secrets)\.([^}]+)\}`)

// SecretSource returns the value of a secret.
type SecretSource func(name string) (string, bool)

// scope is what the references of a run can see.
type scope struct {
	params  map[string]any
	run     map[string]any
	tasks   map[string]any // output by task ID
	secrets SecretSource
	used    map[string]bool // secret values that were handed out
}

// expand returns a copy of a configuration value with all references replaced.
func (s *scope) expand(value any) (any, error) {
	switch v := value.(type) {
	case string:
		return s.expandString(v)
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			e, err := s.expand(item)
			if err != nil {
				return nil, err
			}
			out[k] = e
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			e, err := s.expand(item)
			if err != nil {
				return nil, err
			}
			out[i] = e
		}
		return out, nil
	default:
		return value, nil
	}
}

func (s *scope) expandString(text string) (string, error) {
	var firstErr error
	result := reference.ReplaceAllStringFunc(text, func(match string) string {
		m := reference.FindStringSubmatch(match)
		value, err := s.lookup(m[1], m[2])
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return ""
		}
		return asText(value)
	})
	return result, firstErr
}

// fill is expandString for a part of an expression: a text that is nothing but one
// reference becomes the value itself.
func (s *scope) fill(text string) (any, error) {
	if m := reference.FindStringSubmatch(text); m != nil && m[0] == text {
		return s.lookup(m[1], m[2])
	}
	return s.expandString(text)
}

func (s *scope) lookup(root, path string) (any, error) {
	if root == "secrets" {
		value, ok := s.secrets(path)
		if !ok {
			return nil, fmt.Errorf("secret %q is not set (environment variable %s%s)", path, SecretPrefix, path)
		}
		if value != "" {
			s.used[value] = true
		}
		return value, nil
	}

	var current any = map[string]map[string]any{"params": s.params, "run": s.run, "tasks": s.tasks}[root]
	for _, part := range strings.Split(path, ".") {
		switch v := current.(type) {
		case map[string]any:
			next, ok := v[part]
			if !ok {
				return nil, fmt.Errorf("${%s.%s} does not exist", root, path)
			}
			current = next
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(v) {
				return nil, fmt.Errorf("${%s.%s}: no element %q", root, path, part)
			}
			current = v[i]
		default:
			return nil, fmt.Errorf("${%s.%s} does not exist", root, path)
		}
	}
	return current, nil
}

// asText writes a value the way it looks in JSON, but strings without quotes.
func asText(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}

// minSecretLine is the length from which a line of a secret is hidden on its own.
// Shorter ones, like the braces of a JSON file, are common in other texts.
const minSecretLine = 8

// mask removes the secrets that were used from a text that will be stored.
func (s *scope) mask(text string) string {
	if len(s.used) == 0 {
		return text
	}
	hidden := map[string]bool{}
	hide := func(secret string) {
		if secret == "" {
			return
		}
		hidden[secret] = true
		if quoted, err := json.Marshal(secret); err == nil {
			hidden[string(quoted[1:len(quoted)-1])] = true
		}
	}
	for secret := range s.used {
		hide(secret)
		hide(strings.TrimSpace(secret)) // the end of an output is trimmed too
		if lines := strings.Split(secret, "\n"); len(lines) > 1 {
			for _, line := range lines {
				if line = strings.TrimSpace(line); len(line) >= minSecretLine {
					hide(line)
				}
			}
		}
	}
	// Longest first: a secret can be the beginning of another one.
	list := slices.SortedFunc(maps.Keys(hidden), func(a, b string) int {
		return cmp.Or(len(b)-len(a), strings.Compare(a, b))
	})
	for _, secret := range list {
		text = strings.ReplaceAll(text, secret, "***")
	}
	if kept, ok := strings.CutSuffix(text, script.Truncated); ok {
		text = maskCut(kept, list) + script.Truncated
	}
	return text
}

// maskCut hides the beginning of a secret at the end of a text that was cut off there.
func maskCut(text string, secrets []string) string {
	longest := 0
	for _, secret := range secrets {
		for n := min(len(secret), len(text)); n > max(longest, 3); n-- {
			if strings.HasSuffix(text, secret[:n]) {
				longest = n
			}
		}
	}
	if longest > 0 {
		return text[:len(text)-longest] + "***"
	}
	return text
}

// maskValue does the same in a decoded JSON value. A number that holds a secret
// becomes a text.
func (s *scope) maskValue(value any) any {
	switch v := value.(type) {
	case string:
		return s.mask(v)
	case json.Number:
		if masked := s.mask(v.String()); masked != v.String() {
			return masked
		}
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[s.mask(k)] = s.maskValue(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = s.maskValue(item)
		}
		return out
	}
	return value
}
