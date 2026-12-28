import { describe, test } from 'vitest';
import { eventOf, thousandRows } from './dispatch.fixture';
import { createKeymap } from './keymap';

// One keydown against a thousand bindings: the budget is 0.2 ms. Run by hand, `pnpm bench ui-next/shell/core/keymap/dispatch.bench.ts`; it is on no CI job.

const rows = thousandRows();
const keymap = createKeymap({ platform: 'other', nativeWindow: true, defaults: rows });
const hit = eventOf(rows.at(-1)?.chord ?? '');
const miss = {
  code: 'KeyZ',
  key: 'z',
  ctrlKey: false,
  altKey: false,
  shiftKey: false,
  metaKey: false,
};

describe('one keydown against 1,000 bindings', () => {
  test('a key that is bound', async ({ bench }) => {
    await bench('a key that is bound', () => {
      keymap.find({ ...hit }, ['global', 'panel']);
    }).run();
  });

  test('a key that is not bound', async ({ bench }) => {
    await bench('a key that is not bound', () => {
      keymap.find({ ...miss }, ['global', 'panel']);
    }).run();
  });
});
