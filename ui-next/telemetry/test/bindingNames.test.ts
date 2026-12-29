import { test } from 'vitest';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { buildTable, renderModule } from '../tools/genBindingNames';
import { BINDING_NAMES } from '../bindingNames.gen';

// The committed table is what the generator makes of the committed bindings: `task bindings` regenerates both, and
// `task check:bindings-check` fails on a stale table too. This test says the same in the component tests.
const repo = resolve(dirname(fileURLToPath(import.meta.url)), '../../..')
  .split('\\')
  .join('/');

test('bindingNames.gen.ts is fresh: the generator writes exactly the committed file from the committed bindings', () => {
  const { table, collisions } = buildTable(join(repo, 'packages/omniviewdev-runtime/src'));
  assert.deepEqual(collisions, []);
  const committed = readFileSync(join(repo, 'ui-next/telemetry/bindingNames.gen.ts'), 'utf8');
  assert.equal(
    renderModule(table),
    committed,
    "stale: run 'task bindings' (or 'pnpm gen:binding-names') and commit the result",
  );
  assert.deepEqual({ ...BINDING_NAMES }, table);
});

test('every name is <Service>.<Method>, and the telemetry binding is in the table', () => {
  const names = Object.values(BINDING_NAMES);
  assert.ok(names.length > 100);
  for (const name of names) {
    assert.match(name, /^[A-Za-z_][\w]*\.[A-Z]\w*$/);
  }

  assert.ok(names.includes('TelemetryClient.IngestFrontend'));
});
