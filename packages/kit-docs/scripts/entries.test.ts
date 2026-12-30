import assert from 'node:assert/strict';
import { join } from 'node:path';
import { test } from 'node:test';
import { kitEntries, kitSpecifiers, partEntries, ROOT } from './entries.ts';

const kit = join(import.meta.dirname, '../../kit');

test('every module the Kit publishes is an entry, and the stylesheet is only a name', () => {
  assert.deepEqual(
    kitEntries(kit)
      .map(({ specifier }) => specifier)
      .sort(),
    kitSpecifiers(kit)
      .filter((name) => !name.endsWith('.css'))
      .sort(),
  );
});

test('a part is imported from the entry that holds it', () => {
  const parts = partEntries(kit);
  assert.equal(parts.get('DataTable')?.specifier, ROOT);
  assert.equal(parts.get('LaneCell')?.specifier, `${ROOT}/cells`);
  assert.equal(parts.get('LaneCell')?.report, 'api/kit-cells.api.md');
});
