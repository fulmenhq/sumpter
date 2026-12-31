//go:build linux && !amd64 && !arm64

package commands

import "context"

func traceIPConnectsWithPtrace(_ context.Context, _ string, _ []string, _ []string) (int, string, error) {
	return 0, "", errPtraceUnsupportedArch
}
