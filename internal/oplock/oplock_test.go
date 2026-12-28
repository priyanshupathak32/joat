package oplock

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// With OPLOCK_TEST_DIR set, the test binary is a process that takes the lock and is
// killed while it holds it.
func TestMain(m *testing.M) {
	if dir := os.Getenv("OPLOCK_TEST_DIR"); dir != "" {
		release, err := Acquire(dir)
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		fmt.Println("held")
		time.Sleep(time.Minute)
		release() // never reached in the test; it keeps the lock file reachable until here
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestOnlyOneHolder(t *testing.T) {
	dir := t.TempDir()
	release, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(dir); !errors.Is(err, ErrBusy) {
		t.Errorf("second Acquire = %v, want ErrBusy", err)
	}
	other, err := Acquire(t.TempDir())
	if err != nil {
		t.Errorf("another repository: %v", err)
	} else {
		other()
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	release, err = Acquire(dir) // the file is still there; only the lock is gone
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	release()
	if _, err := Acquire(dir + "/missing"); err == nil || errors.Is(err, ErrBusy) {
		t.Errorf("no such folder: %v", err)
	}
}

// The reason for an operating system lock: a killed process leaves nothing to clean up.
func TestAKilledProcessReleasesTheLock(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "OPLOCK_TEST_DIR="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	if line != "held\n" {
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatalf("child said %q", line)
	}
	if _, err := Acquire(dir); !errors.Is(err, ErrBusy) {
		t.Errorf("while another process holds it: %v, want ErrBusy", err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	release, err := Acquire(dir)
	if err != nil {
		t.Fatalf("after the kill: %v", err)
	}
	release()
}

// The lock file may belong to someone else, so being allowed to read it must be enough.
// (Root may write anything, so as root this test cannot fail.)
func TestAReadOnlyLockFileIsEnough(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, fileName), nil, 0o444); err != nil {
		t.Fatal(err)
	}
	release, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(dir); !errors.Is(err, ErrBusy) {
		t.Errorf("second Acquire = %v, want ErrBusy", err)
	}
	release()
}
