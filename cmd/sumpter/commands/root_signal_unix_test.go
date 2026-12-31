//go:build unix

package commands

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestExecuteWithSignalManagerSingleSignalCancelsGracefullyWithoutForceExit(t *testing.T) {
	for _, tc := range []struct {
		name string
		sig  syscall.Signal
	}{
		{name: "SIGINT", sig: syscall.SIGINT},
		{name: "SIGTERM", sig: syscall.SIGTERM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var forceExitCount atomic.Int32
			sentinel := errors.New("graceful canceled cleanup complete")

			err := executeWithSignalManager(
				context.Background(),
				func(code int) {
					forceExitCount.Add(1)
				},
				func(ctx context.Context) error {
					if killErr := syscall.Kill(os.Getpid(), tc.sig); killErr != nil {
						return killErr
					}
					select {
					case <-ctx.Done():
						return sentinel
					case <-time.After(3 * time.Second):
						return errors.New("timed out waiting for signal context cancellation")
					}
				},
			)
			if !errors.Is(err, sentinel) {
				t.Fatalf("expected sentinel %v, got %v", sentinel, err)
			}
			if got := forceExitCount.Load(); got != 0 {
				t.Fatalf("expected 0 forced exits on single %s, got %d", tc.name, got)
			}
		})
	}
}

func TestSignalDoubleTapHelperProcess(t *testing.T) {
	if os.Getenv("SUMPTER_TEST_SIGNAL_DOUBLETAP_HELPER") != "1" {
		return
	}
	_ = executeWithSignalManager(context.Background(), func(code int) {
		os.Exit(code)
	}, func(ctx context.Context) error {
		_, _ = os.Stdout.WriteString("READY\n")
		<-ctx.Done()
		_, _ = os.Stdout.WriteString("CANCELED\n")
		time.Sleep(10 * time.Second)
		return nil
	})
	os.Exit(0)
}

func TestExecuteWithSignalManagerDoubleTapSIGINTExits130(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSignalDoubleTapHelperProcess$")
	cmd.Env = append(os.Environ(), "SUMPTER_TEST_SIGNAL_DOUBLETAP_HELPER=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start helper: %v", err)
	}

	buf := make([]byte, 64)
	n, err := stdout.Read(buf)
	if err != nil || string(buf[:n]) != "READY\n" {
		_ = cmd.Process.Kill()
		t.Fatalf("expected READY from helper, got %q (err=%v)", string(buf[:n]), err)
	}

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("first SIGINT: %v", err)
	}

	n, err = stdout.Read(buf)
	if err != nil || string(buf[:n]) != "CANCELED\n" {
		_ = cmd.Process.Kill()
		t.Fatalf("expected CANCELED after first SIGINT, got %q (err=%v)", string(buf[:n]), err)
	}

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("second SIGINT: %v", err)
	}

	waitErr := cmd.Wait()
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		t.Fatalf("expected non-zero exit error on double-tap SIGINT, got %v", waitErr)
	}
	if got := exitErr.ExitCode(); got != 130 {
		t.Fatalf("expected double-tap exit code 130, got %d", got)
	}
}
