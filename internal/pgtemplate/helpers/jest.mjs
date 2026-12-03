// SPDX-License-Identifier: Apache-2.0
// For CI only. Printed by: pit garage pg-template helper jest
//
// Use it as a Jest setupFilesAfterEnv file. It needs the "pg" package and
// Jest in ESM mode. It reads PIT_PG_TEMPLATE and DATABASE_URL (the admin URL).
//
// What it does for each test file:
// - It sets process.env.DATABASE_URL to the URL of a clone, at the top level of
//   this file. Jest runs this file before the test file, so code that reads
//   DATABASE_URL when it is imported gets the URL of the clone.
// - It makes the clone in beforeAll and drops it in afterAll.
// - The admin URL stays in PIT_PG_ADMIN_URL.
//
// What it does not do:
// - The clone does not exist yet when the test file is imported. Code must not
//   connect at import time. A lazy pool is correct.
// - If a test process is killed, the clone stays. The command
//   pit garage pg-template drop removes it (it has the marker pit-clone:).
//   The name has the process id and the start time, so a leftover clone never
//   blocks the next run.
// - It needs PostgreSQL 13 or newer to end open sessions at the end. On older
//   servers it drops the clone without WITH (FORCE).
import { createHash } from 'node:crypto';
import path from 'node:path';
import pg from 'pg';

const NAME_RE = /^[a-z_][a-z0-9_]{0,62}$/;
const template = process.env.PIT_PG_TEMPLATE;
const admin = process.env.PIT_PG_ADMIN_URL || process.env.DATABASE_URL;
if (!template || !admin) {
  throw new Error('PIT_PG_TEMPLATE and DATABASE_URL must be set');
}
if (!NAME_RE.test(template)) {
  throw new Error('PIT_PG_TEMPLATE is not a valid database name');
}

// Same rule as pit garage pg-template clone --key: <template>_<12 hex of SHA-256(key)>.
function cloneName(tpl, key) {
  const suffix = '_' + createHash('sha256').update(key).digest('hex').slice(0, 12);
  return (tpl.length + suffix.length > 63 ? tpl.slice(0, 63 - suffix.length) : tpl) + suffix;
}

async function withAdmin(fn) {
  const client = new pg.Client({ connectionString: admin });
  await client.connect();
  try {
    return await fn(client);
  } finally {
    await client.end();
  }
}

const testPath = expect.getState().testPath || '';
const key = path.relative(process.cwd(), testPath).split(path.sep).join('/');
// The process id and the time make the name unique for each run.
const name = cloneName(template, `${key}:${process.pid}:${Date.now()}`);

const url = new URL(admin);
url.pathname = '/' + name;
process.env.PIT_PG_ADMIN_URL = admin;
process.env.DATABASE_URL = url.toString();

// WITH (FORCE) needs PostgreSQL 13 or newer.
async function dropSql(c) {
  const v = Number((await c.query('SHOW server_version_num')).rows[0].server_version_num);
  return `DROP DATABASE IF EXISTS "${name}"` + (v >= 130000 ? ' WITH (FORCE)' : '');
}

beforeAll(async () => {
  await withAdmin(async (c) => {
    const r = await c.query(`SELECT shobj_description(oid, 'pg_database') AS c FROM pg_database WHERE datname = $1`, [name]);
    if (r.rowCount > 0) {
      if (!String(r.rows[0].c || '').startsWith('pit-clone:')) {
        throw new Error(`database ${name} exists and is not a pit clone`);
      }
      await c.query(await dropSql(c));
    }
    await c.query(`CREATE DATABASE "${name}" TEMPLATE "${template}"`);
    await c.query(`COMMENT ON DATABASE "${name}" IS 'pit-clone:${template}'`);
  });
});

afterAll(async () => {
  await withAdmin(async (c) => c.query(await dropSql(c)));
});
