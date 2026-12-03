// SPDX-License-Identifier: Apache-2.0
// For CI only. Printed by: pit garage pg-template helper jest
//
// Use it as a Jest setupFilesAfterEnv file. It needs the "pg" package.
// Each test file gets a clone of the template database in PIT_PG_TEMPLATE.
// DATABASE_URL in the environment of the test file points to the clone.
// The admin URL stays in PIT_PG_ADMIN_URL. The clone is dropped after the file.
import { createHash } from 'node:crypto';
import path from 'node:path';
import pg from 'pg';

const template = process.env.PIT_PG_TEMPLATE;
const admin = process.env.PIT_PG_ADMIN_URL || process.env.DATABASE_URL;
if (!template || !admin) {
  throw new Error('PIT_PG_TEMPLATE and DATABASE_URL must be set');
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
const name = cloneName(template, key);

beforeAll(async () => {
  await withAdmin(async (c) => {
    await c.query(`DROP DATABASE IF EXISTS "${name}" WITH (FORCE)`);
    await c.query(`CREATE DATABASE "${name}" TEMPLATE "${template}"`);
  });
  const url = new URL(admin);
  url.pathname = '/' + name;
  process.env.PIT_PG_ADMIN_URL = admin;
  process.env.DATABASE_URL = url.toString();
});

afterAll(async () => {
  await withAdmin((c) => c.query(`DROP DATABASE IF EXISTS "${name}" WITH (FORCE)`));
});
