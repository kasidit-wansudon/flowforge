// Package script provides a script execution task handler for workflow execution.
package script

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Truncated ends an output that was longer than the limit.
const Truncated = "\n... (output truncated)"

// Result represents the outcome of a script task execution.
type Result struct {
	Stdout   string        `json:"stdout"`
	Stderr   string        `json:"stderr"`
	ExitCode int           `json:"exit_code"`
	Duration time.Duration `json:"duration"`
	Success  bool          `json:"success"`
	Error    string        `json:"error,omitempty"`
}

// ScriptTaskConfig defines the configuration for a script task.
type ScriptTaskConfig struct {
	Language string            `json:"language" yaml:"language"` // "bash", "python3", "node"
	Script   string            `json:"script" yaml:"script"`
	Timeout  time.Duration     `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	Env      map[string]string `json:"env,omitempty" yaml:"env,omitempty"`
	WorkDir  string            `json:"work_dir,omitempty" yaml:"work_dir,omitempty"`
}

// supportedLanguages maps language names to their interpreter commands.
var supportedLanguages = map[string]languageConfig{
	"bash": {
		Command: "bash",
		Flag:    "-c",
	},
	"sh": {
		Command: "sh",
		Flag:    "-c",
	},
	"python3": {
		Command: "python3",
		Flag:    "-c",
	},
	"python": {
		Command: "python3",
		Flag:    "-c",
	},
	"node": {
		Command: "node",
		Flag:    "-e",
	},
	"nodejs": {
		Command: "node",
		Flag:    "-e",
	},
}

// languageConfig defines how to run a specific language.
type languageConfig struct {
	Command string
	Flag    string
}

// ScriptTaskHandler executes script tasks.
type ScriptTaskHandler struct {
	// AllowedLanguages restricts which languages can be executed.
	// If empty, all supported languages are allowed.
	AllowedLanguages []string

	// MaxOutputSize limits the size of captured stdout/stderr in bytes.
	// Default is 1MB.
	MaxOutputSize int
}

// NewScriptTaskHandler creates a new ScriptTaskHandler.
func NewScriptTaskHandler() *ScriptTaskHandler {
	return &ScriptTaskHandler{
		MaxOutputSize: 1 << 20, // 1MB
	}
}

// Execute runs the script specified by the config.
func (h *ScriptTaskHandler) Execute(ctx context.Context, config ScriptTaskConfig) (*Result, error) {
	if err := h.validate(&config); err != nil {
		return nil, fmt.Errorf("invalid script task config: %w", err)
	}

	// Apply defaults.
	h.applyDefaults(&config)

	langCfg, ok := supportedLanguages[strings.ToLower(config.Language)]
	if !ok {
		return nil, fmt.Errorf("unsupported language: %s", config.Language)
	}

	// Create a context with timeout.
	if config.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, config.Timeout)
		defer cancel()
	}

	// Build the command.
	cmd := exec.CommandContext(ctx, langCfg.Command, langCfg.Flag, config.Script)

	// Set working directory.
	if config.WorkDir != "" {
		cmd.Dir = config.WorkDir
	}

	// Scripts get a small environment and their own variables. The environment of
	// the server stays private, it can hold secrets.
	cmd.Env = []string{}
	for _, name := range []string{"PATH", "HOME", "LANG", "TZ", "TMPDIR"} {
		if v, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	for k, v := range config.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}

	// End everything the script has started, not only the interpreter.
	stopGroup(cmd)
	cmd.WaitDelay = 2 * time.Second

	// Capture stdout and stderr.
	stdout, stderr := &limitedBuffer{max: h.maxOutput()}, &limitedBuffer{max: h.maxOutput()}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	// Execute.
	start := time.Now()
	err := cmd.Run()
	duration := time.Since(start)
	if err != nil && cmd.Process != nil {
		killGroup(cmd) // what a failed script has left behind
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		// The script itself is done and fine, but something it started in the
		// background still held its output.
		err = nil
		fmt.Fprintln(stderr, "a process that the script left in the background was stopped")
	}

	result := &Result{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		Duration: duration,
	}

	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			result.ExitCode = -1
			result.Success = false
			result.Error = fmt.Sprintf("script timed out after %s", config.Timeout)
		} else if ctx.Err() == context.Canceled {
			result.ExitCode = -1
			result.Success = false
			result.Error = "script execution was cancelled"
		} else if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
			result.Success = false
			result.Error = fmt.Sprintf("script exited with code %d", result.ExitCode)
		} else {
			result.ExitCode = -1
			result.Success = false
			result.Error = err.Error()
		}
	} else {
		result.ExitCode = 0
		result.Success = true
	}

	return result, nil
}

// validate checks the script task configuration.
func (h *ScriptTaskHandler) validate(config *ScriptTaskConfig) error {
	if config.Script == "" {
		return fmt.Errorf("script is required")
	}
	if config.Language == "" {
		return fmt.Errorf("language is required")
	}

	if err := CheckLanguage(config.Language); err != nil {
		return err
	}
	lang := strings.ToLower(config.Language)

	// Check allowed languages.
	if len(h.AllowedLanguages) > 0 {
		allowed := false
		for _, l := range h.AllowedLanguages {
			if strings.ToLower(l) == lang {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("language %q is not in the allowed list", config.Language)
		}
	}

	// Validate working directory if specified.
	if config.WorkDir != "" {
		info, err := os.Stat(config.WorkDir)
		if err != nil {
			return fmt.Errorf("work_dir %q: %w", config.WorkDir, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("work_dir %q is not a directory", config.WorkDir)
		}
	}

	return nil
}

// CheckLanguage reports whether scripts can be written in a language.
func CheckLanguage(name string) error {
	if _, ok := supportedLanguages[strings.ToLower(name)]; !ok {
		return fmt.Errorf("unsupported language %q; supported: bash, sh, python3, python, node, nodejs", name)
	}
	return nil
}

// applyDefaults sets default values for the config.
func (h *ScriptTaskHandler) applyDefaults(config *ScriptTaskConfig) {
	if config.Timeout <= 0 {
		config.Timeout = 5 * time.Minute
	}
}

func (h *ScriptTaskHandler) maxOutput() int {
	if h.MaxOutputSize <= 0 {
		return 1 << 20 // 1MB default
	}
	return h.MaxOutputSize
}

// limitedBuffer keeps the first max bytes and drops the rest, so that a script
// cannot fill the memory of the server.
type limitedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); len(p) > room {
		b.buf.Write(p[:room])
		b.truncated = true
	} else {
		b.buf.Write(p)
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	if b.truncated {
		return b.buf.String() + Truncated
	}
	return b.buf.String()
}

// ParseConfig parses a generic config map into a ScriptTaskConfig.
func ParseConfig(config map[string]any) (ScriptTaskConfig, error) {
	data, err := json.Marshal(config)
	if err != nil {
		return ScriptTaskConfig{}, fmt.Errorf("failed to marshal config: %w", err)
	}

	var cfg ScriptTaskConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ScriptTaskConfig{}, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	return cfg, nil
}
