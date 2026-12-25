package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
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

func TestServeRefusesOpenAddressWithoutToken(t *testing.T) {
	t.Setenv("FLOWFORGE_TOKEN", "")
	if err := run([]string{"serve", "-addr", ":0", "-db", filepath.Join(t.TempDir(), "x.db")}, nil); err == nil {
		t.Error("server started")
	}
}
