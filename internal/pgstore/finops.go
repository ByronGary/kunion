package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ByronGary/kunion/internal/finops"
)

// FinOpsStore is finops.Store on Postgres (tables finops_accounts,
// finops_costs and finops_docs, migration 0008). Every write bumps the
// account's version in the same transaction.
type FinOpsStore struct{ s *Store }

var _ finops.Store = (*FinOpsStore)(nil)

// FinOps returns the cost store on s.
func (s *Store) FinOps() *FinOpsStore { return &FinOpsStore{s: s} }

// finopsTimeout bounds one call (a large account's backfill writes many
// rows).
const finopsTimeout = 2 * time.Minute

func bumpVersion(ctx context.Context, tx pgx.Tx, source string) error {
	_, err := tx.Exec(ctx, `INSERT INTO finops_accounts (source, version, updated_at) VALUES ($1, 1, now())
ON CONFLICT (source) DO UPDATE SET version = finops_accounts.version + 1, updated_at = now()`, source)
	return err
}

type costKey struct {
	start                time.Time
	dim1, dim2, currency string
}

// Replace implements finops.Store.
func (st *FinOpsStore) Replace(ctx context.Context, source string, cube finops.Cube, g finops.Granularity, from, to time.Time, rows []finops.Row) error {
	ctx, cancel := context.WithTimeout(ctx, finopsTimeout)
	defer cancel()
	// One row per key: amounts the provider split are summed.
	sum := map[costKey]float64{}
	var order []costKey
	for _, r := range rows {
		start := r.Start.UTC()
		if start.Before(from) || !start.Before(to) {
			continue
		}
		k := costKey{time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC), r.Dim1, r.Dim2, r.Currency}
		if _, ok := sum[k]; !ok {
			order = append(order, k)
		}
		sum[k] += r.Amount
	}
	err := pgx.BeginFunc(ctx, st.s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM finops_costs WHERE source = $1 AND cube = $2 AND granularity = $3 AND start_date >= $4 AND start_date < $5`,
			source, string(cube), string(g), from.UTC(), to.UTC()); err != nil {
			return err
		}
		if len(order) > 0 {
			_, err := tx.CopyFrom(ctx, pgx.Identifier{"finops_costs"},
				[]string{"source", "cube", "granularity", "start_date", "dim1", "dim2", "currency", "amount"},
				pgx.CopyFromSlice(len(order), func(i int) ([]any, error) {
					k := order[i]
					return []any{source, string(cube), string(g), k.start, k.dim1, k.dim2, k.currency, sum[k]}, nil
				}))
			if err != nil {
				return err
			}
		}
		return bumpVersion(ctx, tx, source)
	})
	if err != nil {
		return fmt.Errorf("pgstore: finops replace %s %s: %w", cube, g, err)
	}
	return nil
}

// Load implements finops.Store.
func (st *FinOpsStore) Load(ctx context.Context, source string) ([]finops.Row, error) {
	ctx, cancel := context.WithTimeout(ctx, finopsTimeout)
	defer cancel()
	rs, err := st.s.pool.Query(ctx, `SELECT cube, granularity, start_date, dim1, dim2, currency, amount::float8 FROM finops_costs WHERE source = $1`, source)
	if err != nil {
		return nil, fmt.Errorf("pgstore: finops load: %w", err)
	}
	defer rs.Close()
	var out []finops.Row
	for rs.Next() {
		var r finops.Row
		var cube, g string
		if err := rs.Scan(&cube, &g, &r.Start, &r.Dim1, &r.Dim2, &r.Currency, &r.Amount); err != nil {
			return nil, fmt.Errorf("pgstore: finops load: %w", err)
		}
		r.Cube, r.Granularity, r.Start = finops.Cube(cube), finops.Granularity(g), r.Start.UTC()
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		return nil, fmt.Errorf("pgstore: finops load: %w", err)
	}
	return out, nil
}

// PruneDays implements finops.Store.
func (st *FinOpsStore) PruneDays(ctx context.Context, source string, before time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, finopsTimeout)
	defer cancel()
	err := pgx.BeginFunc(ctx, st.s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM finops_costs WHERE source = $1 AND granularity = 'day' AND start_date < $2`, source, before.UTC())
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return bumpVersion(ctx, tx, source)
	})
	if err != nil {
		return fmt.Errorf("pgstore: finops prune: %w", err)
	}
	return nil
}

// GetDoc implements finops.Store.
func (st *FinOpsStore) GetDoc(ctx context.Context, source, key string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, settingsTimeout)
	defer cancel()
	var v string
	err := st.s.pool.QueryRow(ctx, `SELECT value::text FROM finops_docs WHERE source = $1 AND key = $2`, source, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, finops.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("pgstore: finops doc %s: %w", key, err)
	}
	return json.RawMessage(v), nil
}

// PutDoc implements finops.Store.
func (st *FinOpsStore) PutDoc(ctx context.Context, source, key string, value json.RawMessage) error {
	if !json.Valid(value) {
		return errors.New("pgstore: finops doc is not JSON")
	}
	ctx, cancel := context.WithTimeout(ctx, settingsTimeout)
	defer cancel()
	err := pgx.BeginFunc(ctx, st.s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO finops_docs (source, key, value, updated_at) VALUES ($1, $2, $3::jsonb, now())
ON CONFLICT (source, key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, source, key, string(value)); err != nil {
			return err
		}
		return bumpVersion(ctx, tx, source)
	})
	if err != nil {
		return fmt.Errorf("pgstore: finops doc %s: %w", key, err)
	}
	return nil
}

// Version implements finops.Store.
func (st *FinOpsStore) Version(ctx context.Context, source string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, settingsTimeout)
	defer cancel()
	var v int64
	err := st.s.pool.QueryRow(ctx, `SELECT version FROM finops_accounts WHERE source = $1`, source).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("pgstore: finops version: %w", err)
	}
	return v, nil
}
