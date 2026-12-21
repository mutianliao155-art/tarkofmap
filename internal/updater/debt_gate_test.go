package updater

import (
	"errors"
	"sync"
	"testing"
)

// No server, disk, or success callback: exercise progress transitions and retry.
func TestDebtProgressFailureThenCleanRetry(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	if !TryStart() {
		t.Fatal("initial ownership")
	}
	var wg sync.WaitGroup
	for _, n := range []int{-42, 30, 91, 23, 80, 7} {
		wg.Add(1)
		go func(n int) { defer wg.Done(); setUpdatePercent(n) }(n)
	}
	wg.Wait()
	if got := StatusSnapshot().Percent; got != 91 {
		t.Fatalf("concurrent max=%d", got)
	}
	setUpdatePercent(501)
	setUpdatePercent(-1)
	if got := StatusSnapshot().Percent; got != 100 {
		t.Fatalf("clamped=%d", got)
	}
	Finish(errors.New("fixture read failed"))
	bad := StatusSnapshot()
	if bad.Running || bad.Done || bad.Error != "fixture read failed" {
		t.Fatalf("failure=%+v", bad)
	}
	if !TryStart() {
		t.Fatal("retry denied")
	}
	s := StatusSnapshot()
	if !s.Running || s.Done || s.Percent != 0 || s.Error != "" || s.Updated != "" {
		t.Fatalf("dirty retry=%+v", s)
	}
}

func TestDebtStatusSnapshotCopiesMsgs(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	updateMu.Lock()
	updateState.Msgs = []string{"a", "b"}
	updateMu.Unlock()

	snap := StatusSnapshot()
	snap.Msgs[0] = "mutated"
	snap.Msgs = append(snap.Msgs, "c")

	again := StatusSnapshot()
	if len(again.Msgs) != 2 || again.Msgs[0] != "a" || again.Msgs[1] != "b" {
		t.Fatalf("StatusSnapshot leaked slice backing array: %#v", again.Msgs)
	}
}
