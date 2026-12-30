//go:build linux

package commands

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var errPtraceUnsupportedArch = errors.New("ptrace connect tracer not implemented on this architecture")

// TestLinuxConnectTraceHelperProcess is invoked only as a subprocess by
// TestLinuxZeroNetworkConnectSyscalls to prove that the active syscall tracer
// positively detects an outbound AF_INET connect() syscall.
func TestLinuxConnectTraceHelperProcess(t *testing.T) {
	if os.Getenv("SUMPTER_TEST_CONNECT_HELPER") != "1" {
		return
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		os.Exit(2)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	conn, dialErr := net.DialTimeout("tcp4", addr, 500*time.Millisecond)
	if dialErr == nil && conn != nil {
		_ = conn.Close()
	}
	os.Exit(0)
}

type connectTracerFunc func(ctx context.Context, exe string, args []string, env []string) (ipConnects int, output string, err error)

func selectLinuxConnectTracer(t *testing.T) connectTracerFunc {
	t.Helper()
	selfExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	helperArgs := []string{"-test.run=^TestLinuxConnectTraceHelperProcess$"}
	helperEnv := append(proxyEnv(t.TempDir(), ""), "SUMPTER_TEST_CONNECT_HELPER=1")

	if straceBin, lookErr := exec.LookPath("strace"); lookErr == nil {
		tracer := func(ctx context.Context, exe string, args []string, env []string) (int, string, error) {
			return traceIPConnectsWithStrace(ctx, straceBin, exe, args, env)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		count, out, probeErr := tracer(ctx, selfExe, helperArgs, helperEnv)
		if probeErr == nil && count >= 1 {
			return tracer
		}
		t.Logf("strace present (%s) but unusable in this environment (count=%d, err=%v, out=%s); trying pure-Go ptrace fallback", straceBin, count, probeErr, strings.TrimSpace(out))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	count, out, ptraceErr := traceIPConnectsWithPtrace(ctx, selfExe, helperArgs, helperEnv)
	if ptraceErr != nil {
		if errors.Is(ptraceErr, errPtraceUnsupportedArch) || errors.Is(ptraceErr, syscall.EPERM) || errors.Is(ptraceErr, syscall.ENOSYS) || errors.Is(ptraceErr, syscall.EACCES) {
			if isTruthyCIEnv() {
				t.Fatalf("Linux syscall connect tracing is required in CI but unavailable: %v", ptraceErr)
			}
			t.Skipf("Linux syscall connect tracing unavailable in this sandbox/container: %v", ptraceErr)
		}
		t.Fatalf("positive-control ptrace probe failed: %v (output: %s)", ptraceErr, out)
	}
	if count < 1 {
		t.Fatalf("positive-control ptrace probe observed %d IP connect syscalls, want >= 1", count)
	}
	return traceIPConnectsWithPtrace
}

func isTruthyCIEnv() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("CI")))
	return v != "" && v != "0" && v != "false"
}

func traceIPConnectsWithStrace(ctx context.Context, straceBin, exe string, args []string, env []string) (int, string, error) {
	traceDir, err := os.MkdirTemp("", "sumpter-strace-*")
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = os.RemoveAll(traceDir) }()

	traceFile := filepath.Join(traceDir, "connect.trace")
	// --kill-on-exit configures kernel PTRACE_O_EXITKILL inside strace so
	// Go's pidfd-backed CommandContext cancellation atomically terminates all
	// tracees when strace exits, without signaling a raw numeric PGID.
	straceArgs := append([]string{"--kill-on-exit", "-qq", "-f", "-e", "trace=connect", "-o", traceFile, "--", exe}, args...)
	cmd := exec.CommandContext(ctx, straceBin, straceArgs...) // #nosec G204 -- controlled test binary and trace flags
	cmd.Env = env
	cmd.WaitDelay = 2 * time.Second
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	runErr := cmd.Run()

	traceBytes, readErr := os.ReadFile(traceFile) // #nosec G304 -- traceFile created inside temp dir above
	if runErr != nil {
		return 0, combined.String(), runErr
	}
	if readErr != nil {
		return 0, combined.String(), readErr
	}

	ipConnects := 0
	for _, line := range strings.Split(string(traceBytes), "\n") {
		if strings.Contains(line, "connect(") && (strings.Contains(line, "AF_INET") || strings.Contains(line, "AF_INET6")) {
			ipConnects++
		}
	}
	return ipConnects, combined.String(), nil
}

func TestLinuxZeroNetworkConnectSyscalls(t *testing.T) {
	tracer := selectLinuxConnectTracer(t)

	dir := t.TempDir()
	recipeDir, _, _, inputPath, cfgPath := writeSyntheticWidgetFixture(t, dir, "https://json-schema.org/draft/2020-12/schema", "")
	env := append(proxyEnv(t.TempDir(), ""), "SUMPTER_TEST_CLI_HELPER=1")

	commands := []struct {
		name string
		args []string
	}{
		{
			name: "version",
			args: []string{"version"},
		},
		{
			name: "validate",
			args: []string{"validate", cfgPath},
		},
		{
			name: "recipes_run_extract_2020_12",
			args: []string{
				"recipes", "run", "extract", recipeDir,
				"--files", inputPath,
				"--output-path", filepath.Join(dir, "out"),
				"--format", "ndjson",
			},
		},
	}

	for _, tc := range commands {
		t.Run(tc.name, func(t *testing.T) {
			exe, fullArgs := offlineCLIHelperInvocation(t, tc.args...)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			ipConnects, out, err := tracer(ctx, exe, fullArgs, env)
			if err != nil {
				t.Fatalf("%s failed under Linux connect tracer: %v\n%s", tc.name, err, out)
			}
			if ipConnects != 0 {
				t.Fatalf("%s issued %d AF_INET/AF_INET6 connect() syscall(s), want 0\noutput:\n%s", tc.name, ipConnects, out)
			}
		})
	}
}
