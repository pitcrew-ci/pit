# SPDX-License-Identifier: Apache-2.0
# For CI only. Printed by: pit garage pg-template helper pytest
#
# Put it in conftest.py. It needs the "psycopg" package (version 3).
# Each test module gets a clone of the template database in PIT_PG_TEMPLATE.
# DATABASE_URL in the environment of the module points to the clone.
# The admin URL stays in PIT_PG_ADMIN_URL. The clone is dropped after the module.
# It works with pytest-xdist: each worker runs whole modules.
import hashlib
import os
from pathlib import Path
from urllib.parse import urlsplit, urlunsplit

import psycopg
import pytest


def _clone_name(template: str, key: str) -> str:
    # Same rule as pit garage pg-template clone --key.
    suffix = "_" + hashlib.sha256(key.encode()).hexdigest()[:12]
    if len(template) + len(suffix) > 63:
        template = template[: 63 - len(suffix)]
    return template + suffix


@pytest.fixture(scope="module", autouse=True)
def pit_pg_clone(request):
    template = os.environ.get("PIT_PG_TEMPLATE")
    admin = os.environ.get("PIT_PG_ADMIN_URL") or os.environ.get("DATABASE_URL")
    if not template or not admin:
        pytest.fail("PIT_PG_TEMPLATE and DATABASE_URL must be set")
    key = Path(str(request.module.__file__)).resolve().relative_to(Path.cwd().resolve()).as_posix()
    name = _clone_name(template, key)
    with psycopg.connect(admin, autocommit=True) as conn:
        conn.execute(f'DROP DATABASE IF EXISTS "{name}" WITH (FORCE)')
        conn.execute(f'CREATE DATABASE "{name}" TEMPLATE "{template}"')
    parts = urlsplit(admin)
    old = {k: os.environ.get(k) for k in ("DATABASE_URL", "PIT_PG_ADMIN_URL")}
    os.environ["PIT_PG_ADMIN_URL"] = admin
    os.environ["DATABASE_URL"] = urlunsplit(parts._replace(path="/" + name))
    try:
        yield os.environ["DATABASE_URL"]
    finally:
        for k, v in old.items():
            if v is None:
                os.environ.pop(k, None)
            else:
                os.environ[k] = v
        with psycopg.connect(admin, autocommit=True) as conn:
            conn.execute(f'DROP DATABASE IF EXISTS "{name}" WITH (FORCE)')
