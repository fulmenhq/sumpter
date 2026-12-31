package commands

import (
	"context"
	"testing"
)

func TestExecuteWithSignalManagerSequentialReuse(t *testing.T) {
	for i := 0; i < 5; i++ {
		called := false
		err := executeWithSignalManager(context.Background(), nil, func(ctx context.Context) error {
			called = true
			if ctx.Err() != nil {
				t.Fatalf("iteration %d: unexpected canceled context: %v", i, ctx.Err())
			}
			return nil
		})
		if err != nil {
			t.Fatalf("iteration %d: executeWithSignalManager failed: %v", i, err)
		}
		if !called {
			t.Fatalf("iteration %d: run callback was not invoked", i)
		}
	}
}
