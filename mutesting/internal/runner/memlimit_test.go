package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// When set, the test binary allocates forever instead of running tests,
// like a mutant that made a loop endless.
const runawayEnv = "RUNNER_TEST_RUNAWAY_ALLOC"

func TestMain(m *testing.M) {
	if os.Getenv(runawayEnv) != "" {
		var hold [][]byte
		for {
			b := make([]byte, 64<<20)
			for i := range b {
				b[i] = 1
			}
			hold = append(hold, b)
		}
	}
	os.Exit(m.Run())
}

func TestApplyTestMemoryLimitUnsetLeavesTestFlagsAlone(t *testing.T) {
	s := &Settings{Strings: map[string]string{"test_flags": "-short"}, Ints: map[string]int{}}
	if err := s.applyTestMemoryLimit(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := s.Strings["test_flags"]; got != "-short" {
		t.Errorf("test_flags = %q, want %q", got, "-short")
	}
}

func TestApplyTestMemoryLimitAddsExecWrapper(t *testing.T) {
	scratch := t.TempDir()
	s := &Settings{
		Strings: map[string]string{"test_flags": "-short"},
		Ints:    map[string]int{"test_memory_limit_mb": 512},
	}
	if err := s.applyTestMemoryLimit(scratch); err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(scratch, "test_memory_limit.sh")
	if got, want := s.Strings["test_flags"], "-short -exec="+wrapper; got != want {
		t.Errorf("test_flags = %q, want %q", got, want)
	}
	script, err := os.ReadFile(wrapper)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "ulimit -d 524288") {
		t.Errorf("wrapper does not cap at 512 MiB:\n%s", script)
	}
	args := strings.Join(s.toolArgs("/tmp/config.yaml", []string{"."}), " ")
	if !strings.Contains(args, "--test-flags=-short -exec="+wrapper) {
		t.Errorf("tool args do not carry the wrapper: %s", args)
	}
}

func TestTestMemoryLimitStopsRunawayAllocation(t *testing.T) {
	if raceEnabled {
		t.Skip("a -race binary can't start under a data limit; mutants don't run with -race")
	}
	scratch := t.TempDir()
	s := &Settings{Ints: map[string]int{"test_memory_limit_mb": 512}}
	if err := s.applyTestMemoryLimit(scratch); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Same call go test -exec makes: wrapper, then the binary and its flags.
	cmd := exec.Command(filepath.Join(scratch, "test_memory_limit.sh"), self, "-test.run=^$")
	cmd.Env = append(os.Environ(), runawayEnv+"=1")
	var out []byte
	done := make(chan error, 1)
	go func() {
		var err error
		out, err = cmd.CombinedOutput()
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("runaway child exited 0 under a 512 MiB cap:\n%s", out)
		}
		if !strings.Contains(string(out), "out of memory") {
			t.Errorf("child failed, but not from the memory cap (%v):\n%s", err, out)
		}
	case <-time.After(60 * time.Second):
		cmd.Process.Kill()
		t.Fatal("runaway child still running after 60s under a 512 MiB cap")
	}
}
