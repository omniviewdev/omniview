// @vitest-environment node
import { describe, expect, it, vi } from 'vitest';
import { generate, repository, surfaces, type Repository } from './contract-index.ts';
import { cssItems } from './css-tokens.ts';
import type { Snapshot } from './surface.ts';

const tokens = 'packages/kit/src/generated/tokens.css';
const layers = 'packages/kit/src/styles/layers.css';

function withFile(path: string, change: (text: string) => string): Repository {
  return {
    ...repository,
    read(name) {
      const text = repository.read(name);
      if (name !== path || text === undefined) {
        return text;
      }
      const next = change(text);
      expect(next).not.toBe(text);
      return next;
    },
  };
}

// The other surfaces are read from the API reports and the installed React, which no test here changes, and reading them is most of what `generate` costs: each is read once, with the file.
for (const surface of surfaces.filter(({ id }) => id !== 'host/css-tokens@1')) {
  const items = surface.items(repository);
  vi.spyOn(surface, 'items').mockReturnValue(items);
}

const sheet = `@layer ov.tokens {
  :root { --ov-gap: 4px; --ov-wide: calc(var(--ov-unused) * 2); }
  [data-ov-theme='dark'] { --ov-ink: white; }
  [data-ov-theme='light'] { --ov-ink: black; }
  .shell { --shell-gap: var(--ov-gap); --ov-plugin-acme: 1px; }
}
/* --ov-commented: 1px; */
`;

// The generator type-checks every report: seconds on a loaded machine. The limit only stops a hang.
describe('the CSS surface of the kit', { timeout: 120_000 }, () => {
  it('lists each declared token once, and the plugin layer, and nothing that is only used', () => {
    expect(
      [...cssItems(sheet, '@layer ov.base, ov.plugin, ov.components;').keys].sort(),
    ).toStrictEqual(['layer:ov.plugin', 'token:--ov-gap', 'token:--ov-ink', 'token:--ov-wide']);
  });

  it.each([
    ['a list without it', '@layer ov.base, ov.components;'],
    // A block is not the list: it does not place the layer below the components.
    ['only a block of it', '@layer ov.plugin { a { color: red } }'],
  ])('refuses a layer order with no place for ov.plugin: %s', (_, order) => {
    expect(() => cssItems(sheet, order)).toThrow('ov.plugin');
  });

  it('starts a surface with no history at revision 0, and gives a new token the next revision', () => {
    const path = 'backend/internal/contractindex/snapshots/host__css-tokens@1.json';
    const read = (from: Repository): Snapshot =>
      JSON.parse(generate(from).get(path) ?? '{}') as Snapshot;
    const without: Repository = {
      ...repository,
      read: (name) => (name === path ? undefined : repository.read(name)),
    };
    const first = read(without);
    expect(first.revision).toBe(0);
    expect(first.items.filter(({ since }) => since !== 0)).toStrictEqual([]);

    const added = withFile(tokens, (text) =>
      text.replace(
        /^\s*--ov-radius-mark:.*$/m,
        '$&\n    --ov-added: 1px;\n    --ov-plugin-added: 1px;\n    /* --ov-commented: 1px; */',
      ),
    );
    const next = read({
      ...added,
      read: (name) => (name === path ? JSON.stringify(first) : added.read(name)),
    });
    expect(next.revision).toBe(1);
    expect(next.items.filter(({ since }) => since !== 0)).toStrictEqual([
      { key: 'token:--ov-added', since: 1 },
    ]);
    expect(next.items).toHaveLength(first.items.length + 1);
  });

  it('refuses the removal of a token, and of the plugin layer', () => {
    expect(() =>
      generate(withFile(tokens, (text) => text.replaceAll(/^\s*--ov-radius-mark:.*\n/gm, ''))),
    ).toThrow('token:--ov-radius-mark from host/css-tokens@1');
    expect(() =>
      generate(
        withFile(layers, (text) => text.replace('ov.plugin, ov.components', 'ov.components')),
      ),
    ).toThrow('ov.plugin');
  });
});
