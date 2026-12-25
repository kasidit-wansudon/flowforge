package runner

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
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

// mask removes the secrets that were used from a text that will be stored.
func (s *scope) mask(text string) string {
	for secret := range s.used {
		text = strings.ReplaceAll(text, secret, "***")
		if quoted, err := json.Marshal(secret); err == nil {
			text = strings.ReplaceAll(text, string(quoted[1:len(quoted)-1]), "***")
		}
	}
	return text
}
