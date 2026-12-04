package store

import (
	"context"
	"database/sql"
)

// querier is satisfied by *sql.DB and *sql.Tx.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// queryAll runs query and scans every row with scan. It returns nil (not an
// empty slice) when no rows match, and the rows are closed before it returns,
// so a caller inside a transaction can issue writes right after.
func queryAll[T any](ctx context.Context, q querier, scan func(scannable) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return scanAll(rows, scan)
}

// scanAll drains and closes rows, scanning each with scan. For callers that
// must inspect the QueryContext error themselves before scanning.
func scanAll[T any](rows *sql.Rows, scan func(scannable) (T, error)) ([]T, error) {
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// queryColumn is queryAll for a single-column result (ids, tags).
func queryColumn[T any](ctx context.Context, q querier, query string, args ...any) ([]T, error) {
	return queryAll(ctx, q, func(r scannable) (T, error) {
		var v T
		err := r.Scan(&v)
		return v, err
	}, query, args...)
}
