import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { CellView, LinkProvider, type LinkHandler } from '@omniviewdev/kit';
import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { admitCell } from './cell.js';

// What the host admits, the kit draws: every valid file of the corpus, at the edge of every limit and range, goes through admission and then through `CellView`, and none of them throws or draws nothing, bar the one mark that
// is blank by design. A cell that admission took and the part cannot draw would be a plugin's data that crashes a page.

const handler: LinkHandler = { hrefOf: ({ page }) => `#/${page}`, onOpen: () => undefined };
const where = join(dirname(fileURLToPath(import.meta.url)), 'cell-corpus', 'valid');
const FILES = readdirSync(where)
  .filter((file) => file.endsWith('.json'))
  .sort();

describe('CellView against the valid corpus', () => {
  it.each(FILES)('draws %s', (file) => {
    const admitted = admitCell(JSON.parse(readFileSync(join(where, file), 'utf8')));
    if (typeof admitted === 'string') {
      throw new TypeError(`${file} is refused: ${admitted}`);
    }

    const { container } = render(
      <LinkProvider handler={handler}>
        <CellView cell={admitted} />
      </LinkProvider>,
    );
    const blank = admitted.kind === 'mark' && admitted.state === 'none';
    expect(container.childNodes.length > 0, file).toBe(!blank);
  });
});
