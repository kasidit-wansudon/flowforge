package main

import (
	"bytes"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kasidit-wansudon/flowforge/internal/store"
	"github.com/kasidit-wansudon/flowforge/internal/workflow/definition"
)

func TestExamplesAreValid(t *testing.T) {
	files, err := filepath.Glob("../../examples/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples: %v", err)
	}
	var out bytes.Buffer
	if err := run(append([]string{"validate"}, files...), &out); err != nil {
		t.Errorf("%v\n%s", err, out.String())
	}
}

func TestRunFile(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"run", "-p", "name=Ann", "../../examples/hello.yaml"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Hello Ann") || !strings.Contains(out.String(), "has 9 characters") {
		t.Errorf("output:\n%s", out.String())
	}

	out.Reset()
	if err := run([]string{"run", "../../examples/hello.yaml"}, &out); err == nil || !strings.Contains(out.String(), "${params.name} does not exist") {
		t.Errorf("missing parameter: %v\n%s", err, out.String())
	}
}

// Starting the server again by mistake must not touch the runs of the first one.
func TestServeOnBusyAddressChangesNothing(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	path := filepath.Join(t.TempDir(), "x.db")
	open := func() *store.Store {
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	if err := db.CreateRun(&store.Run{ID: "r", Status: store.StatusRunning, Definition: &definition.WorkflowDefinition{}}); err != nil {
		t.Fatal(err)
	}
	serve := []string{"serve", "-addr", busy.Addr().String(), "-db", path}
	if err := run(serve, nil); !errors.Is(err, store.ErrInUse) {
		t.Errorf("database in use: %v", err)
	}
	_ = db.Close()
	if err := run(serve, nil); err == nil {
		t.Error("server started on a busy address")
	}
	db = open()
	defer db.Close()
	if r, err := db.Run("r"); err != nil || r.Status != store.StatusRunning {
		t.Errorf("run: %+v %v", r, err)
	}
}

func TestServeRefusesOpenAddressWithoutToken(t *testing.T) {
	t.Setenv("FLOWFORGE_TOKEN", "")
	if err := run([]string{"serve", "-addr", ":0", "-db", filepath.Join(t.TempDir(), "x.db")}, nil); err == nil {
		t.Error("server started")
	}
}
