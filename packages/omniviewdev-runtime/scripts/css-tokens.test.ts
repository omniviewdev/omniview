// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { generate, repository, type Repository } from './contract-index.ts';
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
    expect([...cssItems(sheet, '@layer ov.base, ov.plugin, ov.components;').keys].sort()).toStrictEqual([
      'layer:ov.plugin',
      'token:--ov-gap',
      'token:--ov-ink',
      'token:--ov-wide',
    ]);
  });

  it.each([
    ['a list without it', '@layer ov.base, ov.components;'],
    // A block is not the list: it does not place the layer below the components.
    ['only a block of it', '@layer ov.plugin { a { color: red } }'],
  ])('refuses a layer order with no place for ov.plugin: %s', (_, order) => {
    expect(() => cssItems(sheet, order)).toThrow('ov.plugin');
  });

  it('holds every token that the kit declares, at its first revision', () => {
    const text = repository.read('backend/internal/contractindex/snapshots/host__css-tokens@1.json');
    expect(text).toBeDefined();
    const snapshot = JSON.parse(text ?? '{}') as Snapshot;
    const declared = new Set([...(repository.read(tokens) ?? '').matchAll(/(?<![\w-])(--ov-[\w-]+)\s*:/g)].map((match) => `token:${match[1]}`));
    expect(snapshot.items.map(({ key }) => key)).toStrictEqual(['layer:ov.plugin', ...[...declared].sort()]);
    expect(snapshot.revision).toBe(0);
    expect(snapshot.items.every(({ since }) => since === 0)).toBe(true);
  });

  it('refuses the removal of a token, and of the plugin layer', () => {
    expect(() => generate(withFile(tokens, (text) => text.replaceAll(/^\s*--ov-radius-mark:.*\n/gm, '')))).toThrow('token:--ov-radius-mark from host/css-tokens@1');
    expect(() => generate(withFile(layers, (text) => text.replace('ov.plugin, ov.components', 'ov.components')))).toThrow('ov.plugin');
  });
});
