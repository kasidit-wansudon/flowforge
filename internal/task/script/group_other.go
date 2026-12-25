//go:build !unix

package script

import "os/exec"

// stopGroup does nothing here: cancellation ends only the interpreter itself.
func stopGroup(*exec.Cmd) {}
