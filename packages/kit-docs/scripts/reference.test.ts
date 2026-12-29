import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import type { PropGroup } from './props.ts';
import { buildApi, buildProps, type ApiFile, type PropsFile } from './reference.ts';

const docs = fileURLToPath(new URL('..', import.meta.url));

const group = (name: string, props: PropGroup['props']): PropGroup => ({ name, props });
const prop = (
  name: string,
  type: string,
  extra: Partial<PropGroup['props'][number]> = {},
): PropGroup['props'][number] => ({ name, type, required: false, description: '', ...extra });

test('a prop is a row of its part and its variant, with its type as the page shows it', () => {
  const { rows } = buildProps('abc', [
    {
      part: 'Button',
      propGroups: [
        group('Button', [
          prop('label', 'string', { required: true }),
          prop('size', "'compact' | 'standard' | undefined", { defaultValue: "'standard'" }),
          prop('[key: `data-${string}`]', 'string'),
        ]),
      ],
    },
    {
      part: 'Chip',
      propGroups: [
        group('Chip — StaticChip', [prop('count', 'number | undefined')]),
        group('Chip — ToggleChip', [
          prop('count', 'number | undefined'),
          prop('pressed', 'boolean | undefined'),
        ]),
      ],
    },
  ]);
  assert.deepEqual(rows, [
    { name: 'label', part: 'Button', variant: '', type: 'string', required: true },
    {
      name: 'size',
      part: 'Button',
      variant: '',
      type: "'compact' | 'standard'",
      required: false,
      default: "'standard'",
    },
    { name: 'count', part: 'Chip', variant: 'StaticChip', type: 'number', required: false },
    { name: 'count', part: 'Chip', variant: 'ToggleChip', type: 'number', required: false },
    { name: 'pressed', part: 'Chip', variant: 'ToggleChip', type: 'boolean', required: false },
  ]);
});

test('an export is its kind and its owner, a callable has its signature on one line, and a provider is marked', () => {
  const declarations = new Map<string, string[]>([
    ['useTheme', ['export function useTheme(): ThemeState;']],
    ['ThemeProvider', ['export function ThemeProvider(input: ThemeProviderProps): JSX.Element;']],
    ['Wide', [`export function Wide(input: {\n  a: ${'x'.repeat(300)};\n}): void;`]],
    ['THEMES', ["export const THEMES: readonly ['void'];"]],
    ['ThemeProviderProps', ['export type ThemeProviderProps = {};']],
    ['ThemeCatalog', ['export class ThemeCatalog {\n  get(): void;\n}']],
  ]);
  const { exports } = buildApi(
    'abc',
    [
      { name: 'useTheme', kind: 'hook', owner: 'Theming' },
      { name: 'ThemeProvider', kind: 'function', owner: 'Theming' },
      { name: 'Wide', kind: 'function', owner: 'Wide', part: 'Wide' },
      { name: 'THEMES', kind: 'const', owner: 'Theming' },
      { name: 'ThemeProviderProps', kind: 'type', owner: 'Theming' },
      { name: 'ThemeCatalog', kind: 'class', owner: 'Theming' },
    ],
    declarations,
  );
  assert.deepEqual(exports[0], {
    name: 'useTheme',
    kind: 'hook',
    owner: 'Theming',
    signature: 'useTheme(): ThemeState',
  });
  assert.deepEqual(exports[1], {
    name: 'ThemeProvider',
    kind: 'function',
    owner: 'Theming',
    signature: 'ThemeProvider(input: ThemeProviderProps): JSX.Element',
    provider: true,
  });
  assert.equal(exports[2]?.part, 'Wide');
  assert.ok((exports[2]?.signature?.length ?? 0) <= 220 && exports[2]?.signature?.endsWith('…'));
  assert.equal(exports[3]?.signature, "const THEMES: readonly ['void']");
  // A type and a class are their names; a name that ends like a provider is not one unless it is called.
  assert.deepEqual(exports[4], { name: 'ThemeProviderProps', kind: 'type', owner: 'Theming' });
  assert.deepEqual(exports[5], { name: 'ThemeCatalog', kind: 'class', owner: 'Theming' });
});

// The page reads the files that `node scripts/generate.ts` writes.
test('the files of the indexes are what the pages load: every prop of every part, and every export of the package', () => {
  const read = <T>(file: string): T => {
    const path = join(docs, 'public', file);
    if (!existsSync(path))
      throw new Error(`Run \`node scripts/generate.ts\` first: ${file} is not there.`);
    return JSON.parse(readFileSync(path, 'utf8')) as T;
  };
  const props = read<PropsFile>('reference/props.json');
  const api = read<ApiFile>('reference/api.json');
  assert.ok(props.rows.length > 1000, `${props.rows.length} props`);
  assert.equal(
    props.rows.some(({ name }) => name.startsWith('[')),
    false,
  );
  const label = props.rows.filter(({ name }) => name === 'label');
  assert.ok(label.length >= 60, `label is in ${label.length} rows`);
  assert.ok(props.rows.find(({ name, part }) => name === 'onRowActivate' && part === 'DataTable'));
  assert.ok(api.exports.length > 700, `${api.exports.length} exports`);
  assert.equal(api.exports.find(({ name }) => name === 'useTheme')?.kind, 'hook');
  assert.deepEqual(
    api.exports
      .filter(({ provider }) => provider)
      .map(({ name }) => name)
      .filter((name) => ['ThemeProvider', 'MenuHost', 'TooltipHost'].includes(name))
      .sort(),
    ['MenuHost', 'ThemeProvider', 'TooltipHost'],
  );
});
