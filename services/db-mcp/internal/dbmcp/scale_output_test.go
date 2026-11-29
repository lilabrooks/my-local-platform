//go:build unix

package dbmcp

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScaleRejectsUnusableOutputBeforeSetup(t *testing.T) {
	script, err := filepath.Abs("../../scale/run.sh")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	occupied := filepath.Join(root, "existing")
	if err := os.Mkdir(occupied, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(occupied, "keep")
	if err := os.WriteFile(sentinel, []byte("previous run"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{occupied, filepath.Join(root, "missing", "new")} {
		cmd := exec.Command("bash", script, dest)
		cmd.Dir = root
		output, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(output), "under an existing parent") {
			t.Fatalf("destination %q: want output preflight failure, got %v, %s", dest, err, output)
		}
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "previous run" {
		t.Fatalf("existing result changed: %q, %v", data, err)
	}
}
