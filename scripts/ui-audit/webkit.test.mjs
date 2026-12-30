import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import test from 'node:test';

// Run the shipped config: a rule that silently misses the target tree is a failure.
test('Oxlint distinguishes unstable keys and ambiguous wheel listeners from intentional choices', (t) => {
  const dir = mkdtempSync('ui-next/webkit-lint-');
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const cases = `
    const a = <DataTable getRowKey={r => r.id} />;
    const b = <Kit.DataTable getRowKey={function (r) { return r.id; }} />;
    const c = <DataTable getRowKey={rowKey} />;
    const d = <Other getRowKey={r => r.id} />;
    el.addEventListener('wheel', observe);
    el.addEventListener('wheel', observe, true);
    el.addEventListener('wheel', observe, { capture: true });
    el.addEventListener('wheel', observe, { passive: true });
    el.addEventListener('wheel', cancel, { passive: false });
    el.addEventListener('wheel', observe, options);
    el.addEventListener('scroll', observe);
  `;
  for (const file of ['View.tsx', 'View.test.tsx']) writeFileSync(join(dir, file), cases);
  const result = spawnSync('node_modules/.bin/oxlint', ['--format=json', dir], {
    encoding: 'utf8',
  });
  assert.equal(result.status, 1, result.stderr || result.stdout);
  const { diagnostics } = JSON.parse(result.stdout);
  const hits = diagnostics.filter((d) => d.code?.includes('webkit'));
  assert.deepEqual(hits.map((d) => d.labels[0].span.line).sort(), [2, 3, 6, 7, 8]);
  assert.ok(hits.every((d) => d.filename.endsWith('/View.tsx')));
});
