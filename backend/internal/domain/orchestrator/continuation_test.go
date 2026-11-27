package orchestrator

import (
	"fmt"
	"sync"
	"testing"
)

func continuationTestTree() *Tree {
	tr := NewTree("s1", nil)
	tr.Register(Node{ID: "s1/domain-1", ParentID: "s1", Role: "domain", Status: StatusRunning})
	_, _ = tr.SetExecutionIdentity("s1/domain-1", "task-1", "attempt-1", "run-1", 1)
	tr.Pause("s1/domain-1", "context threshold")
	_, _ = tr.SetContinuationRequest("s1/domain-1", "task-1", "attempt-1", "run-1", "cp-1", "context_threshold", 0)
	return tr
}

func TestBeginContinuationValidatesIdentityAndIsIdempotent(t *testing.T) {
	tr := continuationTestTree()
	if _, _, err := tr.BeginContinuation("s1/domain-1", "other", "cp-1", "run-1", "run-2", "other", "retry"); err == nil {
		t.Fatal("non-direct parent must be rejected")
	}
	if _, _, err := tr.BeginContinuation("s1/domain-1", "s1", "old-cp", "run-1", "run-2", "s1", "retry"); err == nil {
		t.Fatal("stale checkpoint must be rejected")
	}
	if _, _, err := tr.BeginContinuation("s1/domain-1", "s1", "cp-1", "old-run", "run-2", "s1", "retry"); err == nil {
		t.Fatal("stale run must be rejected")
	}

	first, started, err := tr.BeginContinuation("s1/domain-1", "s1", "cp-1", "run-1", "run-2", "s1", "deliverable")
	if err != nil || !started {
		t.Fatalf("first approval failed: started=%v err=%v", started, err)
	}
	if first.TaskID != "task-1" || first.AttemptID != "attempt-1" || first.RunID != "run-2" || first.ContinuationSeq != 1 {
		t.Fatalf("unexpected execution identity: %+v", first)
	}
	for _, expected := range []string{"run-1", "run-2"} {
		duplicate, started, err := tr.BeginContinuation("s1/domain-1", "s1", "cp-1", expected, "run-3", "s1", "deliverable")
		if err != nil || started || duplicate.RunID != "run-2" {
			t.Fatalf("duplicate approval must not start another run: expected=%s node=%+v started=%v err=%v", expected, duplicate, started, err)
		}
	}
	if _, _, err := tr.BeginContinuation("s1/domain-1", "s1", "cp-1", "run-stale", "run-3", "s1", "deliverable"); err == nil {
		t.Fatal("an unrelated third run must not be treated as an idempotent approval")
	}
}

func TestBeginContinuationConcurrentApprovalStartsOnce(t *testing.T) {
	tr := continuationTestTree()
	const callers = 24
	var wg sync.WaitGroup
	var mu sync.Mutex
	startedCount := 0
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, started, err := tr.BeginContinuation("s1/domain-1", "s1", "cp-1", "run-1", fmt.Sprintf("run-next-%d", i), "s1", "deliverable")
			if err != nil {
				t.Errorf("approval %d failed: %v", i, err)
				return
			}
			if started {
				mu.Lock()
				startedCount++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if startedCount != 1 {
		t.Fatalf("concurrent approvals started %d executions, want exactly 1", startedCount)
	}
}

func TestContinuationStartFailureRetriesSameApprovedRun(t *testing.T) {
	tr := continuationTestTree()
	first, started, err := tr.BeginContinuation("s1/domain-1", "s1", "cp-1", "run-1", "run-2", "s1", "deliverable")
	if err != nil || !started {
		t.Fatalf("first approval failed: %v", err)
	}
	tr.FailContinuationStart("s1/domain-1", "cp-1", first.RunID)
	approved, _ := tr.Get("s1/domain-1")
	if approved.ContinuationDecision != ContinuationApproved {
		t.Fatalf("failed start should return to approved, got %+v", approved)
	}
	for _, expected := range []string{"run-1", "run-2"} {
		tr.FailContinuationStart("s1/domain-1", "cp-1", first.RunID)
		retry, started, err := tr.BeginContinuation("s1/domain-1", "s1", "cp-1", expected, "run-should-not-be-used", "s1", "deliverable")
		if err != nil || !started {
			t.Fatalf("approved retry failed for expected run %s: started=%v err=%v", expected, started, err)
		}
		if retry.RunID != first.RunID || retry.ContinuationSeq != first.ContinuationSeq {
			t.Fatalf("retry must reuse approved run/seq: first=%+v retry=%+v", first, retry)
		}
	}
}

func TestNewCheckpointInvalidatesPreviousApproval(t *testing.T) {
	tr := continuationTestTree()
	approved, started, err := tr.BeginContinuation("s1/domain-1", "s1", "cp-1", "run-1", "run-2", "s1", "deliverable")
	if err != nil || !started {
		t.Fatalf("approval failed: %v", err)
	}
	if _, err := tr.SetContinuationRequest("s1/domain-1", "task-1", "attempt-1", "run-2", "cp-2", "context_threshold", 1); err != nil {
		t.Fatalf("new checkpoint failed: %v", err)
	}
	if _, _, err := tr.BeginContinuation("s1/domain-1", "s1", "cp-1", approved.RunID, "run-3", "s1", "stale"); err == nil {
		t.Fatal("previous checkpoint approval must be obsolete after re-pause")
	}
	n, _ := tr.Get("s1/domain-1")
	if n.CheckpointID != "cp-2" || n.ContinuationDecision != ContinuationPending || n.ContinuationSourceRunID != "" {
		t.Fatalf("new checkpoint must replace old approval: %+v", n)
	}
}
