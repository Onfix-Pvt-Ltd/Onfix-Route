package gateway

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestReceiptBatchCommitVisibilityAndRollback(t *testing.T) {
	f := setup(t, t.TempDir())
	s := f.store
	const n = 16
	// Hold the flush gate while a known number of writers line up. The
	// recorder may only return after the batch commits (or fails in full).
	run := func(fail bool) {
		t.Helper()
		q := &s.receiptsWriter
		q.flush.Lock()
		done := make(chan error, n)
		for i := range n {
			go func() { done <- s.record(Receipt{ID: fmt.Sprint(i)}) }()
		}
		until := time.Now().Add(3 * time.Second)
		for {
			q.mu.Lock()
			full := q.pending != nil && len(q.pending.rows) == n
			q.mu.Unlock()
			if full {
				break
			}
			if time.Now().After(until) {
				q.flush.Unlock()
				t.Fatal("writers did not collect behind the current commit")
			}
			time.Sleep(time.Millisecond)
		}
		if len(done) != 0 {
			q.flush.Unlock()
			t.Fatal("receipt acknowledged before commit")
		}
		q.flush.Unlock()
		for range n {
			if err := <-done; (err != nil) != fail {
				t.Fatalf("wrong batch result %v", err)
			}
		}
	}
	// Force a failure after the first row to catch both partial commits
	// and a writer stuck waiting forever for a failed transaction.
	if _, err := s.db.Exec("CREATE TEMP TRIGGER fail_second BEFORE INSERT ON receipts WHEN (SELECT count(*) FROM receipts)>0 BEGIN SELECT RAISE(ABORT,'test'); END"); err != nil {
		t.Fatal(err)
	}
	run(true)
	if rows, err := s.receipts(); err != nil || len(rows) != 0 {
		t.Fatal("partial commit", err)
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_second"); err != nil {
		t.Fatal(err)
	}
	run(false)
	if rows, err := s.receipts(); err != nil || len(rows) != n {
		t.Fatal("incomplete batch", err)
	}
}

func TestReceiptBatchRetentionAndReopen(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	var wg sync.WaitGroup
	for i := range 300 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f.store.record(Receipt{ID: fmt.Sprintf("test-%03d", i)}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := f.store.record(Receipt{ID: "final"}); err != nil {
		t.Fatal(err)
	}
	rows, err := f.store.receipts()
	if err != nil || len(rows) != 200 || rows[0].ID != "final" {
		t.Fatal("retention", err)
	}
	var ids []string
	for _, row := range rows {
		if slices.Contains(ids, row.ID) {
			t.Fatal("duplicate receipt")
		}
		ids = append(ids, row.ID)
	}
	f.close()
	f.close = nil
	next := setup(t, dir)
	after, err := next.store.receipts()
	if err != nil || len(after) != len(rows) {
		t.Fatal("lost receipts", err)
	}
	for i, row := range after {
		if row.ID != ids[i] {
			t.Fatal("order changed after reopen")
		}
	}
}
