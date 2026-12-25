package trigger

import (
	"testing"
	"time"

	"github.com/kasidit-wansudon/flowforge/internal/workflow/definition"
)

func def(id string, triggers ...definition.TriggerDefinition) *definition.WorkflowDefinition {
	return &definition.WorkflowDefinition{ID: id, Triggers: triggers}
}

func schedule(s string) definition.TriggerDefinition {
	return definition.TriggerDefinition{Type: "cron", Config: map[string]any{"schedule": s}}
}

func TestScheduleStartsAndStops(t *testing.T) {
	started := make(chan string, 10)
	m := NewManager(func(d *definition.WorkflowDefinition, source string, _ map[string]any) error {
		started <- d.ID + " " + source
		return nil
	}, nil)
	m.Run()
	defer m.Stop()

	every := def("tick", schedule("@every 1s"))
	if err := m.Check(every); err != nil {
		t.Fatal(err)
	}
	m.Set(every)
	m.Set(every) // replacing must not double the schedule
	select {
	case got := <-started:
		if got != "tick cron" {
			t.Errorf("got %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the schedule did not start a run")
	}
	m.Remove("tick")
	time.Sleep(1200 * time.Millisecond)
	if n := len(started); n != 0 {
		t.Errorf("%d more runs", n)
	}
}

func TestCheck(t *testing.T) {
	m := NewManager(nil, nil)
	hook := func(config map[string]any) definition.TriggerDefinition {
		return definition.TriggerDefinition{Type: "webhook", Config: config}
	}
	for name, d := range map[string]*definition.WorkflowDefinition{
		"bad schedule":    def("a", schedule("every day")),
		"only a zone":     def("a", schedule("CRON_TZ=Asia/Bangkok")),
		"no secret":       def("a", hook(map[string]any{"path": "x"})),
		"empty path":      def("a", hook(map[string]any{"path": "/", "secret": "s"})),
		"path used twice": def("a", hook(map[string]any{"path": "x", "secret": "s"}), hook(map[string]any{"path": "/x/", "secret": "s"})),
	} {
		if err := m.Check(d); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := m.Check(def("a", schedule("0 6 * * 1-5"), hook(map[string]any{"path": "x", "secret": "s"}))); err != nil {
		t.Error(err)
	}
}
