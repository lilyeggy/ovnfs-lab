package main

// Property for fix f1fa1d1 ("stop and restart wait for daemon process exit").
// The fix replaced "the admin socket stopped accepting" with "the daemon
// process is gone", so the state lock is released before stop/restart returns.
// Its new primitive is processAlive; the laws below pin what a caller may
// conclude from it: this process is alive, a spawned child is alive until it
// exits and reaped, a reaped child is not alive, and an unused pid is not.
// The test runs on Unix and Windows; the Windows implementation uses
// OpenProcess + WaitForSingleObject instead of kill(pid, 0).

import (
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestProcessAliveProperty(t *testing.T) {
	if !processAlive(os.Getpid()) {
		t.Fatal("the test process is not alive")
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessAliveHelper$")
	cmd.Env = append(os.Environ(), "OVNFS_PROCESS_ALIVE_HELPER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	waitFor(t, func() bool { return processAlive(pid) }, "child alive after start")
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("child exit: %v", err)
	}
	waitFor(t, func() bool { return !processAlive(pid) }, "child dead after Wait")

	// A pid no process can hold is not alive. 1<<30 is above every platform's
	// default pid maximum; if it ever names a process, the test is meaningless,
	// so fail rather than pass silently.
	if processAlive(1 << 30) {
		t.Fatalf("processAlive(1<<30) = true")
	}
}

// TestProcessAliveHelper blocks until its stdin closes, then exits normally.
func TestProcessAliveHelper(t *testing.T) {
	if os.Getenv("OVNFS_PROCESS_ALIVE_HELPER") != "1" {
		t.Skip("helper process")
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// waitFor fails the test unless cond becomes true within five seconds.
func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
