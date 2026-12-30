//go:build linux && (amd64 || arm64)

package commands

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
)

const (
	ptraceWaitWall          = 0x40000000 // __WALL: wait for all traced clone/thread children
	ptraceOptionExitKill    = 0x00100000 // PTRACE_O_EXITKILL (Linux UAPI 1 << 20)
	linuxSysPidfdSendSignal = 424        // __NR_pidfd_send_signal (unified across amd64 & arm64)
	linuxSysPidfdOpen       = 434        // __NR_pidfd_open (unified across amd64 & arm64)
)

type ptraceRunResult struct {
	ipConnects int
	output     string
	err        error
}

// traceIPConnectsWithPtrace traces all threads of exe on linux/{amd64,arm64}
// and counts SYS_CONNECT syscalls targeting AF_INET or AF_INET6 addresses.
func traceIPConnectsWithPtrace(ctx context.Context, exe string, args []string, env []string) (int, string, error) {
	resCh := make(chan ptraceRunResult, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		resCh <- runPtraceLoop(ctx, exe, args, env)
	}()
	res := <-resCh
	return res.ipConnects, res.output, res.err
}

func isIPConnectAtAddr(tid int, addrPtr uintptr) bool {
	if addrPtr == 0 {
		return false
	}
	var word [8]byte
	n, err := syscall.PtracePeekData(tid, addrPtr, word[:])
	if err != nil || n < 2 {
		return false
	}
	family := binary.LittleEndian.Uint16(word[:2])
	return family == syscall.AF_INET || family == syscall.AF_INET6
}

func readCapturedOutputFile(f *os.File) string {
	if f == nil {
		return ""
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return ""
	}
	return string(data)
}

func linuxPidfdOpen(pid int) (int, error) {
	fd, _, errno := syscall.Syscall(linuxSysPidfdOpen, uintptr(pid), 0, 0)
	if errno != 0 {
		return -1, errno
	}
	syscall.CloseOnExec(int(fd))
	return int(fd), nil
}

func linuxPidfdKill(fd int) {
	if fd < 0 {
		return
	}
	_, _, _ = syscall.Syscall6(linuxSysPidfdSendSignal, uintptr(fd), uintptr(syscall.SIGKILL), 0, 0, 0, 0)
}

// pidfdRegistry holds open pidfd descriptors for every traced process so
// asynchronous cancellation signals kernel task references rather than raw
// numeric PIDs or PGIDs that could be recycled concurrently with Wait4.
type pidfdRegistry struct {
	mu     sync.Mutex
	killed bool
	closed bool
	fds    []int
}

func (r *pidfdRegistry) registerPID(pid int) error {
	fd, err := linuxPidfdOpen(pid)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		_ = syscall.Close(fd)
		return nil
	}
	if r.killed {
		linuxPidfdKill(fd)
	}
	r.fds = append(r.fds, fd)
	return nil
}

func (r *pidfdRegistry) killAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.killed = true
	for _, fd := range r.fds {
		linuxPidfdKill(fd)
	}
}

func (r *pidfdRegistry) closeAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	for _, fd := range r.fds {
		_ = syscall.Close(fd)
	}
	r.fds = nil
}

func drainRemainingTracees() {
	var ws syscall.WaitStatus
	for {
		_, err := syscall.Wait4(-1, &ws, ptraceWaitWall, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if errors.Is(err, syscall.ECHILD) || err != nil {
			return
		}
	}
}

func runPtraceLoop(ctx context.Context, exe string, args []string, env []string) ptraceRunResult {
	// Capture tracee stdout/stderr in a temporary *os.File rather than a
	// *bytes.Buffer so os/exec passes the file descriptor directly without
	// spawning background io.Copy goroutines or leaking internal pipes when
	// tracees are reaped directly via syscall.Wait4.
	outFile, err := os.CreateTemp("", "sumpter-ptrace-out-*")
	if err != nil {
		return ptraceRunResult{err: fmt.Errorf("create ptrace output file: %w", err)}
	}
	outPath := outFile.Name()
	defer func() {
		_ = outFile.Close()
		_ = os.Remove(outPath)
	}()

	cmd := exec.Command(exe, args...) // #nosec G204 -- controlled test binary and arguments
	cmd.Env = env
	cmd.Stdout = outFile
	cmd.Stderr = outFile
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Ptrace: true,
	}

	if err := cmd.Start(); err != nil {
		return ptraceRunResult{output: readCapturedOutputFile(outFile), err: err}
	}
	rootPID := cmd.Process.Pid

	// Wait for the initial PTRACE_TRACEME stop before opening pidfd; until this
	// Wait4 returns (and unless it reports Exited/Signaled), rootPID is an
	// un-reaped direct child and cannot be recycled.
	var ws syscall.WaitStatus
	if _, err := syscall.Wait4(rootPID, &ws, 0, nil); err != nil {
		_ = cmd.Process.Kill()
		drainRemainingTracees()
		_ = cmd.Process.Release()
		return ptraceRunResult{output: readCapturedOutputFile(outFile), err: err}
	}
	if ws.Exited() || ws.Signaled() {
		drainRemainingTracees()
		_ = cmd.Process.Release()
		return ptraceRunResult{output: readCapturedOutputFile(outFile), err: fmt.Errorf("tracee exited before ptrace setup: status=%v", ws)}
	}

	reg := &pidfdRegistry{}
	if err := reg.registerPID(rootPID); err != nil {
		// Kernel lacks pidfd_open (< Linux 5.3); kill via os.Process handle while
		// rootPID is still stopped and un-reaped, then drain and report skip/err.
		_ = cmd.Process.Kill()
		drainRemainingTracees()
		_ = cmd.Process.Release()
		return ptraceRunResult{output: readCapturedOutputFile(outFile), err: err}
	}

	loopDone := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			reg.killAll()
		case <-loopDone:
		}
	}()

	finalizeProcess := func(needKill bool) string {
		if needKill {
			reg.killAll()
		}
		drainRemainingTracees()
		close(loopDone)
		<-watchDone
		reg.closeAll()
		_ = cmd.Process.Release()
		return readCapturedOutputFile(outFile)
	}

	opts := syscall.PTRACE_O_TRACESYSGOOD |
		syscall.PTRACE_O_TRACECLONE |
		syscall.PTRACE_O_TRACEFORK |
		syscall.PTRACE_O_TRACEVFORK |
		syscall.PTRACE_O_TRACEEXEC
	if err := syscall.PtraceSetOptions(rootPID, opts|ptraceOptionExitKill); err != nil {
		if fallbackErr := syscall.PtraceSetOptions(rootPID, opts); fallbackErr != nil {
			out := finalizeProcess(true)
			return ptraceRunResult{output: out, err: fallbackErr}
		}
	}

	seenTID := map[int]bool{rootPID: true}
	inSyscall := map[int]bool{}
	ipConnects := 0
	rootExited := false
	rootExitCode := 0

	if err := syscall.PtraceSyscall(rootPID, 0); err != nil {
		out := finalizeProcess(true)
		return ptraceRunResult{output: out, err: err}
	}

	// Drain until the kernel returns ECHILD so newly cloned/forked children
	// whose first stop has not yet arrived are never left behind.
	for {
		tid, waitErr := syscall.Wait4(-1, &ws, ptraceWaitWall, nil)
		if errors.Is(waitErr, syscall.EINTR) {
			continue
		}
		if errors.Is(waitErr, syscall.ECHILD) {
			break
		}
		if waitErr != nil {
			out := finalizeProcess(true)
			return ptraceRunResult{ipConnects: ipConnects, output: out, err: waitErr}
		}

		if ws.Exited() {
			if tid == rootPID {
				rootExited = true
				rootExitCode = ws.ExitStatus()
			}
			delete(seenTID, tid)
			delete(inSyscall, tid)
			continue
		}
		if ws.Signaled() {
			if tid == rootPID {
				rootExited = true
				rootExitCode = 128 + int(ws.Signal())
			}
			delete(seenTID, tid)
			delete(inSyscall, tid)
			continue
		}
		if !ws.Stopped() {
			continue
		}

		firstStop := !seenTID[tid]
		seenTID[tid] = true
		sig := ws.StopSignal()
		cause := ws.TrapCause()

		switch {
		case sig == (syscall.SIGTRAP | 0x80):
			entering := !inSyscall[tid]
			inSyscall[tid] = entering
			if entering {
				if addrPtr, ok := ptraceConnectSockaddrPtr(tid); ok && isIPConnectAtAddr(tid, addrPtr) {
					ipConnects++
				}
			}
			_ = syscall.PtraceSyscall(tid, 0)

		case sig == syscall.SIGTRAP && cause != 0:
			// Register forked/vforked child processes with pidfd while the parent
			// is stopped in ptrace (before the child can run or exit).
			if cause == syscall.PTRACE_EVENT_FORK || cause == syscall.PTRACE_EVENT_VFORK {
				if childPID, msgErr := syscall.PtraceGetEventMsg(tid); msgErr == nil && childPID > 0 {
					_ = reg.registerPID(int(childPID))
				}
			}
			_ = syscall.PtraceSyscall(tid, 0)

		case firstStop && (sig == syscall.SIGSTOP || sig == syscall.SIGTRAP):
			// Newly attached clone thread's initial ptrace stop.
			_ = syscall.PtraceSyscall(tid, 0)

		case sig == syscall.SIGTRAP:
			_ = syscall.PtraceSyscall(tid, 0)

		default:
			// Forward genuine runtime signals (such as Go's SIGURG async preemption).
			_ = syscall.PtraceSyscall(tid, int(sig))
		}
	}

	out := finalizeProcess(!rootExited)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ptraceRunResult{
			ipConnects: ipConnects,
			output:     out,
			err:        ctxErr,
		}
	}
	if !rootExited {
		return ptraceRunResult{
			ipConnects: ipConnects,
			output:     out,
			err:        errors.New("ptrace loop ended before root process exited"),
		}
	}
	if rootExitCode != 0 {
		return ptraceRunResult{
			ipConnects: ipConnects,
			output:     out,
			err:        fmt.Errorf("traced process exited with code %d", rootExitCode),
		}
	}
	return ptraceRunResult{
		ipConnects: ipConnects,
		output:     out,
	}
}
