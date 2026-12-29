import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import { TOKEN_NAMES } from '../../kit/src/generated/tokenNames.ts';
import { readTokenUsage } from './tokenUsage.ts';

test('a selector that the formatter wrapped is reported on one line', () => {
  const kit = mkdtempSync(join(tmpdir(), 'token-usage-'));
  const write = (file: string, text: string) => {
    mkdirSync(dirname(join(kit, file)), { recursive: true });
    writeFileSync(join(kit, file), text);
  };
  try {
    write('src/components/Row/index.ts', "export { Row } from './Row.ts';\n");
    write(
      'src/components/Row/Row.ts',
      "import styles from './Row.module.css';\nexport const Row = () => styles.row;\n",
    );
    write(
      'src/components/Row/Row.module.css',
      `@media (min-width: 1px) {\n  .row:is(\n      a,\n      b\n    )\n    > .row {\n    color: var(${TOKEN_NAMES[0]});\n  }\n}\n`,
    );
    assert.deepEqual(
      readTokenUsage(kit, ['Row']).Row.map((use) => use.selector),
      ['@media (min-width: 1px) → .row:is(a, b) > .row'],
    );
  } finally {
    rmSync(kit, { recursive: true, force: true });
  }
});
