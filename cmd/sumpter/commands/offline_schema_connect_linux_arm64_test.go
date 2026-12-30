//go:build linux && arm64

package commands

import (
	"syscall"
	"unsafe"
)

const (
	ptraceGetRegSet = 0x4204 // PTRACE_GETREGSET
	elfNTPrStatus   = 1      // NT_PRSTATUS
)

type arm64UserPtRegs struct {
	Regs   [31]uint64
	Sp     uint64
	Pc     uint64
	Pstate uint64
}

// ptraceConnectSockaddrPtr inspects linux/arm64 syscall-enter registers via
// PTRACE_GETREGSET and returns the sockaddr pointer (X1) when X8 == SYS_CONNECT.
func ptraceConnectSockaddrPtr(tid int) (uintptr, bool) {
	var regs arm64UserPtRegs
	iov := syscall.Iovec{
		Base: (*byte)(unsafe.Pointer(&regs)),
		Len:  uint64(unsafe.Sizeof(regs)),
	}
	_, _, errno := syscall.Syscall6(
		syscall.SYS_PTRACE,
		ptraceGetRegSet,
		uintptr(tid),
		elfNTPrStatus,
		uintptr(unsafe.Pointer(&iov)),
		0,
		0,
	)
	if errno != 0 {
		return 0, false
	}
	if regs.Regs[8] != syscall.SYS_CONNECT {
		return 0, false
	}
	return uintptr(regs.Regs[1]), true
}
