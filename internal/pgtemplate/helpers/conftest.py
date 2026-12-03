# SPDX-License-Identifier: Apache-2.0
# For CI only. Printed by: pit garage pg-template helper pytest
#
# Put it in the conftest.py of the rootdir. It needs the "psycopg" package
# (version 3). It reads PIT_PG_TEMPLATE and DATABASE_URL (the admin URL).
#
# What it does:
# - It makes one clone for each pytest process, in pytest_configure. With
#   pytest-xdist, each worker makes its own clone. The controller makes none.
#   This works with each --dist mode.
# - It sets os.environ["DATABASE_URL"] to the clone before pytest collects the
#   tests. Code that reads DATABASE_URL at import time gets the clone.
# - It drops the clone in pytest_unconfigure. The admin URL stays in
#   PIT_PG_ADMIN_URL.
#
# What it does not do:
# - The clone is shared by all tests of one process, not made for each test
#   file. Tests must clean their data, for example with a transaction that
#   rolls back.
# - If the process is killed, the clone stays. The command
#   pit garage pg-template drop removes it (it has the marker pit-clone:).
# - It needs PostgreSQL 13 or newer to end open sessions at the end. On older
#   servers it drops the clone without WITH (FORCE).
import hashlib
import os
import re

import psycopg

_NAME_RE = re.compile(r"^[a-z_][a-z0-9_]{0,62}$")
_state = {}


def _clone_name(template: str, key: str) -> str:
    # Same rule as pit garage pg-template clone --key.
    suffix = "_" + hashlib.sha256(key.encode()).hexdigest()[:12]
    if len(template) + len(suffix) > 63:
        template = template[: 63 - len(suffix)]
    return template + suffix


def _drop_sql(conn, name: str) -> str:
    # WITH (FORCE) needs PostgreSQL 13 or newer.
    version = int(conn.execute("SHOW server_version_num").fetchone()[0])
    return f'DROP DATABASE IF EXISTS "{name}"' + (" WITH (FORCE)" if version >= 130000 else "")


def pytest_configure(config):
    # The xdist controller has numprocesses and no workerinput.
    if getattr(config.option, "numprocesses", None) and not hasattr(config, "workerinput"):
        return
    template = os.environ.get("PIT_PG_TEMPLATE")
    admin = os.environ.get("PIT_PG_ADMIN_URL") or os.environ.get("DATABASE_URL")
    if not template or not admin:
        raise RuntimeError("PIT_PG_TEMPLATE and DATABASE_URL must be set")
    if not _NAME_RE.match(template):
        raise RuntimeError("PIT_PG_TEMPLATE is not a valid database name")
    worker = config.workerinput["workerid"] if hasattr(config, "workerinput") else "main"
    # The process id makes the name unique when two pytest runs share a server.
    name = _clone_name(template, f"pytest:{os.getpid()}:{worker}")
    with psycopg.connect(admin, autocommit=True) as conn:
        row = conn.execute(
            "SELECT shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = %s", (name,)
        ).fetchone()
        if row is not None:
            if not (row[0] or "").startswith("pit-clone:"):
                raise RuntimeError(f"database {name} exists and is not a pit clone")
            conn.execute(_drop_sql(conn, name))
        conn.execute(f'CREATE DATABASE "{name}" TEMPLATE "{template}"')
        conn.execute(f"COMMENT ON DATABASE \"{name}\" IS 'pit-clone:{template}'")
    url = psycopg.conninfo.make_conninfo(admin, dbname=name)
    if admin.startswith(("postgres://", "postgresql://")):
        from urllib.parse import urlsplit, urlunsplit

        url = urlunsplit(urlsplit(admin)._replace(path="/" + name))
    _state.update(admin=admin, name=name)
    os.environ["PIT_PG_ADMIN_URL"] = admin
    os.environ["DATABASE_URL"] = url


def pytest_unconfigure(config):
    if not _state:
        return
    with psycopg.connect(_state["admin"], autocommit=True) as conn:
        conn.execute(_drop_sql(conn, _state["name"]))
    _state.clear()
