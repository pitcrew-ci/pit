// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import "fmt"

// Strategy names.
const (
	StrategyAuto     = "auto"
	StrategyClone    = "clone"
	StrategyFileCopy = "file_copy"
	StrategyWalLog   = "wal_log"
	StrategyLegacy   = "legacy"
)

// Pick selects the copy strategy and the reason. want is auto, clone,
// file_copy, wal_log or legacy. fsync is the value of the server setting
// fsync (on, off, or empty when unknown).
//
// auto follows what we measured: before PostgreSQL 15 it is legacy; with
// fsync off it is file_copy; with fsync on or unknown it is wal_log. auto
// never picks clone, because clone was not faster than file_copy.
func Pick(want string, versionNum int, fsync string) (string, string, error) {
	switch want {
	case "", StrategyAuto:
		switch {
		case versionNum < 150000:
			return StrategyLegacy, "the server is older than PostgreSQL 15", nil
		case fsync == "off":
			return StrategyFileCopy, "fsync is off", nil
		case fsync == "on":
			return StrategyWalLog, "fsync is on", nil
		default:
			return StrategyWalLog, "fsync is unknown", nil
		}
	case StrategyClone:
		if versionNum < 180000 {
			return "", "", usagef("strategy clone needs PostgreSQL 18 or newer (server_version_num %d)", versionNum)
		}
	case StrategyFileCopy, StrategyWalLog:
		if versionNum < 150000 {
			return "", "", usagef("strategy %s needs PostgreSQL 15 or newer (server_version_num %d)", want, versionNum)
		}
	case StrategyLegacy:
	default:
		return "", "", usagef("unknown strategy %q: use auto, clone, file_copy, wal_log or legacy", want)
	}
	return want, "set with --strategy", nil
}

// CreateSQL returns the SQL statements that copy template to name.
func CreateSQL(name, template, strategy string) []string {
	base := fmt.Sprintf(`CREATE DATABASE "%s" TEMPLATE "%s"`, name, template)
	switch strategy {
	case StrategyWalLog:
		return []string{base + " STRATEGY = WAL_LOG"}
	case StrategyFileCopy:
		return []string{base + " STRATEGY = FILE_COPY"}
	case StrategyClone:
		return []string{"SET file_copy_method = clone", base + " STRATEGY = FILE_COPY"}
	}
	return []string{base}
}
