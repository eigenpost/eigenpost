// Package recovery keeps the audit trail of administrators' recovery actions
// on other people's accounts, such as turning their two-factor off.
package recovery

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Record is a write-only audit entry for an administrator's recovery action
// on another User's account.
type Record struct {
	ID                  string
	AdministratorUserID string
	AffectedUserID      string
	Action              string
	CreatedAt           time.Time
}

// ActionDisableTwoFactor is the Action of an administrator turning someone's
// two-factor off.
const ActionDisableTwoFactor = "disable_two_factor"

// Log keeps the recovery actions in PostgreSQL. It has no update or delete.
type Log struct {
	pool *pgxpool.Pool
}

// NewLog keeps the recovery actions in the database pool reaches.
func NewLog(pool *pgxpool.Pool) *Log {
	return &Log{pool: pool}
}

// Add appends r; its ID and CreatedAt are the database's.
func (l *Log) Add(ctx context.Context, r Record) error {
	if _, err := l.pool.Exec(ctx,
		`INSERT INTO recovery_action_records (administrator_user_id, affected_user_id, action) VALUES ($1, $2, $3)`,
		r.AdministratorUserID, r.AffectedUserID, r.Action,
	); err != nil {
		return fmt.Errorf("recovery: postgres: insert recovery action record: %w", err)
	}
	return nil
}

// List returns the whole trail, oldest first. Only administrators may read
// it; the caller checks.
func (l *Log) List(ctx context.Context) ([]Record, error) {
	rows, err := l.pool.Query(ctx,
		`SELECT id, administrator_user_id, affected_user_id, action, created_at
		 FROM recovery_action_records ORDER BY created_at`,
	)
	if err != nil {
		return nil, fmt.Errorf("recovery: postgres: list recovery action records: %w", err)
	}
	defer rows.Close()

	var records []Record
	for rows.Next() {
		var r Record
		if err := rows.Scan(&r.ID, &r.AdministratorUserID, &r.AffectedUserID, &r.Action, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("recovery: postgres: list recovery action records: scan: %w", err)
		}
		records = append(records, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("recovery: postgres: list recovery action records: %w", err)
	}
	return records, nil
}
