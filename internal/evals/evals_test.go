package evals

import (
	"context"
	"testing"
)

func TestOfflineEvalHarness(t *testing.T) {
	rep, err := RunAll(context.Background())
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	for _, c := range rep.Cases {
		if !c.Passed {
			t.Errorf("Eval case %s FAILED: %s", c.Name, c.Detail)
		}
	}
	if !rep.PassedAll {
		t.Fatal("Offline eval harness failed")
	}
}
