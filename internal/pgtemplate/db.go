// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"context"
	"errors"
)

// DB is the small part of a PostgreSQL connection that this package uses.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) error
	QueryStrings(ctx context.Context, sql string, args ...any) ([]string, error)
	Close(ctx context.Context) error
}

// Dialer opens a connection. An empty dsn means: read the libpq variables.
// An empty database means: use the database of the dsn.
type Dialer func(ctx context.Context, dsn, database string) (DB, error)

// SQLError is an error with an SQLSTATE code.
type SQLError interface {
	error
	SQLState() string
}

// sqlState returns the SQLSTATE of err, or an empty string.
func sqlState(err error) string {
	var se SQLError
	if errors.As(err, &se) {
		return se.SQLState()
	}
	return ""
}
