//go:build linux && amd64

package commands

import "syscall"

// ptraceConnectSockaddrPtr inspects linux/amd64 syscall-enter registers and
// returns the sockaddr pointer (RSI) when the syscall is SYS_CONNECT.
func ptraceConnectSockaddrPtr(tid int) (uintptr, bool) {
	var regs syscall.PtraceRegs
	if err := syscall.PtraceGetRegs(tid, &regs); err != nil {
		return 0, false
	}
	if regs.Orig_rax != syscall.SYS_CONNECT {
		return 0, false
	}
	return uintptr(regs.Rsi), true
}
