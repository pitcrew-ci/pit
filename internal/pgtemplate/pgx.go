// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type pgxDB struct{ conn *pgx.Conn }

// PgxDialer opens a real connection with pgx. It uses the simple query
// protocol, because CREATE DATABASE cannot run in a transaction.
func PgxDialer(ctx context.Context, dsn, database string) (DB, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	if database != "" {
		cfg.Database = database
	}
	cfg.ConnectTimeout = 10 * time.Second
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &pgxDB{conn: conn}, nil
}

func (d *pgxDB) Exec(ctx context.Context, sql string, args ...any) error {
	_, err := d.conn.Exec(ctx, sql, args...)
	return err
}

func (d *pgxDB) QueryStrings(ctx context.Context, sql string, args ...any) ([]string, error) {
	rows, err := d.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		if len(vals) == 0 || vals[0] == nil {
			out = append(out, "")
			continue
		}
		if s, ok := vals[0].(string); ok {
			out = append(out, s)
		} else {
			out = append(out, fmt.Sprint(vals[0]))
		}
	}
	return out, rows.Err()
}

func (d *pgxDB) Close(ctx context.Context) error { return d.conn.Close(ctx) }
