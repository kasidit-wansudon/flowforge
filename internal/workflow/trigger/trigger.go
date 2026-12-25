// Package trigger starts workflows on a schedule or when a webhook is called.
package trigger

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/robfig/cron/v3"

	"github.com/kasidit-wansudon/flowforge/internal/workflow/definition"
)

// StartFunc starts a run of a definition.
type StartFunc func(def *definition.WorkflowDefinition, trigger string, params map[string]any) error

var (
	// ErrNoHook is returned for paths without a webhook.
	ErrNoHook = errors.New("no webhook at this address")
	// ErrBadSecret is returned when a webhook is called without the right secret.
	ErrBadSecret = errors.New("wrong or missing webhook secret")
)

type hook struct {
	def    *definition.WorkflowDefinition
	secret string // may be a reference to a secret
}

// Manager holds the triggers of all active workflows.
type Manager struct {
	start   StartFunc
	secrets func(name string) (string, bool)
	cron    *cron.Cron

	mu      sync.RWMutex
	entries map[string][]cron.EntryID // by workflow ID
	hooks   map[string]hook           // by path
}

// NewManager creates a Manager. Schedules run after Run.
func NewManager(start StartFunc, secrets func(string) (string, bool)) *Manager {
	return &Manager{
		start: start, secrets: secrets, cron: cron.New(),
		entries: make(map[string][]cron.EntryID), hooks: make(map[string]hook),
	}
}

// Run starts the schedules.
func (m *Manager) Run() { m.cron.Start() }

// Stop ends the schedules.
func (m *Manager) Stop() { m.cron.Stop() }

var secretReference = regexp.MustCompile(`^\$\{secrets\.([^}]+)\}$`)

func text(config map[string]any, key string) string {
	s, _ := config[key].(string)
	return strings.TrimSpace(s)
}

func hookPath(t definition.TriggerDefinition) string {
	return "/" + strings.Trim(text(t.Config, "path"), "/")
}

// Check validates the triggers of a definition and that their webhook addresses are
// not used by another workflow.
func (m *Manager) Check(def *definition.WorkflowDefinition) error {
	if err := Validate(def); err != nil {
		return err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i, t := range def.Triggers {
		if t.Type != "webhook" {
			continue
		}
		path := hookPath(t)
		if h, ok := m.hooks[path]; ok && h.def.ID != def.ID {
			return pathUsed(i, path)
		}
	}
	return nil
}

func pathUsed(i int, path string) error {
	return fmt.Errorf("trigger[%d]: the webhook path %s is used already", i, path)
}

// checkSchedule refuses what the cron library cannot read. It panics when there is
// nothing behind a time zone.
func checkSchedule(spec string) error {
	if (strings.HasPrefix(spec, "TZ=") || strings.HasPrefix(spec, "CRON_TZ=")) && !strings.Contains(spec, " ") {
		return fmt.Errorf("the schedule %q has a time zone but no times", spec)
	}
	_, err := cron.ParseStandard(spec)
	return err
}

// Validate checks what can be known about the triggers of a definition without the
// other workflows.
func Validate(def *definition.WorkflowDefinition) error {
	seen := map[string]bool{}
	for i, t := range def.Triggers {
		switch t.Type {
		case "cron":
			if err := checkSchedule(text(t.Config, "schedule")); err != nil {
				return fmt.Errorf("trigger[%d]: %w", i, err)
			}
		case "webhook":
			path := hookPath(t)
			if path == "/" {
				return fmt.Errorf("trigger[%d]: path must not be empty", i)
			}
			if text(t.Config, "secret") == "" {
				return fmt.Errorf("trigger[%d]: a webhook needs a secret, for example ${secrets.MY_HOOK}", i)
			}
			if seen[path] {
				return pathUsed(i, path)
			}
			seen[path] = true
		}
	}
	return nil
}

// Set replaces the triggers of a workflow. The definition must have passed Check.
func (m *Manager) Set(def *definition.WorkflowDefinition) {
	m.Remove(def.ID)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range def.Triggers {
		switch t.Type {
		case "cron":
			id, err := m.cron.AddFunc(text(t.Config, "schedule"), func() {
				if err := m.start(def, "cron", nil); err != nil {
					slog.Error("scheduled run failed to start", "workflow", def.ID, "err", err)
				}
			})
			if err != nil {
				slog.Error("invalid schedule", "workflow", def.ID, "err", err)
				continue
			}
			m.entries[def.ID] = append(m.entries[def.ID], id)
		case "webhook":
			m.hooks[hookPath(t)] = hook{def: def, secret: text(t.Config, "secret")}
		}
	}
}

// Remove deletes the triggers of a workflow.
func (m *Manager) Remove(workflowID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.entries[workflowID] {
		m.cron.Remove(id)
	}
	delete(m.entries, workflowID)
	for path, h := range m.hooks {
		if h.def.ID == workflowID {
			delete(m.hooks, path)
		}
	}
}

// Hook finds the workflow of a webhook call and checks the secret. The caller sends
// it in X-Webhook-Secret, or signs the body like GitHub in X-Hub-Signature-256.
func (m *Manager) Hook(path string, header http.Header, body []byte) (*definition.WorkflowDefinition, error) {
	m.mu.RLock()
	h, ok := m.hooks["/"+strings.Trim(path, "/")]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNoHook
	}
	secret := h.secret
	if match := secretReference.FindStringSubmatch(secret); match != nil {
		secret, _ = m.secrets(match[1])
	}
	if secret == "" {
		slog.Error("the secret of a webhook is not set", "workflow", h.def.ID)
		return nil, ErrBadSecret
	}

	if signature := header.Get("X-Hub-Signature-256"); signature != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		if hmac.Equal([]byte("sha256="+hex.EncodeToString(mac.Sum(nil))), []byte(signature)) {
			return h.def, nil
		}
		return nil, ErrBadSecret
	}
	if subtle.ConstantTimeCompare([]byte(header.Get("X-Webhook-Secret")), []byte(secret)) == 1 {
		return h.def, nil
	}
	return nil, ErrBadSecret
}
