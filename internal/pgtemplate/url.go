// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// connInfo holds the parts of a DSN that pit needs.
type connInfo struct {
	Host, Port, User, Password, Database string
}

func parseConn(dsn string) (connInfo, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return connInfo{}, err
	}
	return connInfo{Host: cfg.Host, Port: itoa(int(cfg.Port)), User: cfg.User, Password: cfg.Password, Database: cfg.Database}, nil
}

func itoa(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func localHost(h string) bool {
	return h == "" || strings.HasPrefix(h, "/") || h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// URLFor returns a connection URL for database. It takes the other parts from
// dsn, or from the libpq variables when dsn is empty.
func URLFor(dsn, database string) (string, error) {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			return "", err
		}
		u.Path = "/" + database
		u.RawPath = ""
		return u.String(), nil
	}
	ci, err := parseConn(dsn)
	if err != nil {
		return "", err
	}
	u := &url.URL{Scheme: "postgres", Path: "/" + database}
	if ci.User != "" {
		if ci.Password != "" {
			u.User = url.UserPassword(ci.User, ci.Password)
		} else {
			u.User = url.User(ci.User)
		}
	}
	q := url.Values{}
	if strings.HasPrefix(ci.Host, "/") {
		q.Set("host", ci.Host)
	} else {
		u.Host = ci.Host
		if ci.Port != "" {
			u.Host = net.JoinHostPort(ci.Host, ci.Port)
		}
	}
	mode := os.Getenv("PGSSLMODE")
	if i := strings.Index(dsn, "sslmode="); i >= 0 {
		mode = strings.Fields(dsn[i+len("sslmode="):] + " ")[0]
	}
	if mode != "" {
		q.Set("sslmode", mode)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

var ipv4RE = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`)

// redacted is an error whose text has no connection secrets.
type redacted struct {
	msg  string
	orig error
}

func (r *redacted) Error() string { return r.msg }
func (r *redacted) Unwrap() error { return r.orig }

// Redact removes the DSN, the password, the user and the host from the text of
// err. The error keeps its chain, so errors.As still works.
func Redact(dsn string, err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	var secrets, users []string
	add := func(s string) {
		if s != "" {
			secrets = append(secrets, s)
		}
	}
	add(dsn)
	ci, perr := parseConn(dsn)
	if perr == nil {
		add(ci.Password)
		users = append(users, ci.User)
		if len(ci.Host) > 1 {
			add(ci.Host)
		}
	}
	if u, e := url.Parse(dsn); e == nil && u.User != nil {
		if p, ok := u.User.Password(); ok {
			add(p)
		}
		users = append(users, u.User.Username())
		if len(u.Hostname()) > 1 {
			add(u.Hostname())
		}
	}
	add(os.Getenv("PGPASSWORD"))
	// longest first, so a DSN goes before its parts
	for i := range secrets {
		for j := i + 1; j < len(secrets); j++ {
			if len(secrets[j]) > len(secrets[i]) {
				secrets[i], secrets[j] = secrets[j], secrets[i]
			}
		}
	}
	for _, s := range secrets {
		msg = strings.ReplaceAll(msg, s, "***")
		if e := url.QueryEscape(s); e != s {
			msg = strings.ReplaceAll(msg, e, "***")
		}
	}
	// A user name is short and common ("postgres"). Replace it only in the
	// forms where it is a user name, so "postgresql" stays readable.
	for _, u := range users {
		if u == "" {
			continue
		}
		for _, f := range []string{"user=%s", `user "%s"`, `role "%s"`, "//%s@", "//%s:"} {
			msg = strings.ReplaceAll(msg, fmt.Sprintf(f, u), fmt.Sprintf(f, "***"))
		}
	}
	// pgx adds the IP address that a host name resolves to.
	msg = ipv4RE.ReplaceAllString(msg, "***")
	return &redacted{msg: msg, orig: err}
}
