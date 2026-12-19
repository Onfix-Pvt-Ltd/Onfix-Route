package gateway

import (
	"database/sql"
	"sync"
)

// Coalesce only standalone activity receipts that accumulate behind an
// outstanding write. The first request proceeds immediately. All callers
// wait for their commit, so readers see the same durable completion point.
// Budget reservations, tool state and pilot transactions are never batched.
type receiptWriterQueue struct {
	mu      sync.Mutex
	flush   sync.Mutex
	pending *receiptBatch
}

type receiptBatch struct {
	rows [][]byte
	done chan struct{}
	err  error
}

const receiptBatchSize = 32

func (q *receiptWriterQueue) insert(db *sql.DB, raw []byte) error {
	q.mu.Lock()
	for q.pending != nil && len(q.pending.rows) == receiptBatchSize {
		done := q.pending.done
		q.mu.Unlock()
		<-done
		q.mu.Lock()
	}
	b := q.pending
	if b == nil {
		b = &receiptBatch{done: make(chan struct{})}
		q.pending = b
	}
	b.rows = append(b.rows, raw)
	first := len(b.rows) == 1
	q.mu.Unlock()
	if !first {
		<-b.done
		return b.err
	}

	// Only the first caller of each batch competes for the database.
	q.flush.Lock()
	defer q.flush.Unlock()
	q.mu.Lock()
	q.pending = nil
	q.mu.Unlock()
	b.err = commitReceipts(db, b.rows)
	close(b.done)
	return b.err
}

func commitReceipts(db *sql.DB, rows [][]byte) error {
	const insert = "INSERT INTO receipts(item) VALUES(?)"
	if len(rows) == 1 {
		_, err := db.Exec(insert, rows[0])
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(insert)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, row := range rows {
		if _, err := stmt.Exec(row); err != nil {
			return err
		}
	}
	return tx.Commit()
}
