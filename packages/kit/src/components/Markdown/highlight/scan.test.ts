import { expect, it } from 'vitest';
import { scanOf, type Run } from './scan';

const show = (runs: readonly Run[]) =>
  runs
    .flatMap(({ tokens }) =>
      tokens.map(({ role, text }) => (role === undefined ? text : `${role}<${text}>`)),
    )
    .join('');
const colour = (language: string, code: string) => show(scanOf(language)?.read(code) ?? []);

it.each([
  [
    'sh',
    'tool up --wait "$A" # go',
    'function<tool> up annotation<--wait> string<"$A"> comment<# go>',
  ],
  ['yml', 'a-b: "x" # y', 'key<a-b>: string<"x"> comment<# y>'],
  ['yaml', 'url: http://x#y', 'key<url>: http://x#y'],
  ['json', '{"a": [1, null]}', '{key<"a">: [number<1>, keyword<null>]}'],
  ['Go', 'return f(nil)', 'keyword<return> function<f>(keyword<nil>)'],
  ['ts', 'let a: Map', 'keyword<let> aoperator<:> type<Map>'],
  ['dockerfile', 'FROM a AS b', 'keyword<FROM> a keyword<AS> b'],
  ['hcl', 'count = 2', 'key<count> operator<=> number<2>'],
  ['python', 'def f(): # x', 'keyword<def> function<f>()operator<:> comment<# x>'],
  ['sql', "select 'it''s'", "keyword<select> string<'it''s'>"],
  ['diff', '-a\n+b\n c', 'removed<-a>\nadded<+b>\n c'],
  ['toml', '[a]\nb = true', 'type<[a]>\nkey<b> operator<=> keyword<true>'],
])('colours %s', (language, code, expected) => {
  expect(colour(language, code)).toBe(expected);
});

it.each(['json', 'ts', 'go', 'python', 'sql', 'hcl'])(
  'reads a number in %s to its end',
  (language) => {
    const runs = scanOf(language)?.read(`1_0.5e-3 ${'1'.repeat(40)}a`) ?? [];
    expect(runs.flatMap(({ tokens }) => tokens)).toEqual([
      { role: 'number', text: '1_0.5e-3' },
      { role: undefined, text: ` ${'1'.repeat(40)}a` },
    ]);
  },
);

it('colours only the beginning of a line that is very long', () => {
  const line = '1 '.repeat(500);
  const code = `${line}\n"a"\n${line}`;
  const runs = scanOf('json')?.read(code) ?? [];
  const tokens = runs.flatMap((run) => run.tokens);
  expect(tokens.map(({ text }) => text).join('')).toBe(code);
  expect(tokens.filter(({ role }) => role !== undefined)).toHaveLength(401);
  const grown = scanOf('json');
  for (let end = 50; end < code.length; end += 50) {
    grown?.read(code.slice(0, end));
  }

  expect(show(grown?.read(code) ?? [])).toBe(show(runs));
});

it('stops to colour after so many pieces, and loses nothing', () => {
  const code = '1 1 1 1\n'.repeat(3000);
  const runs = scanOf('json')?.read(code) ?? [];
  const grown = scanOf('json');
  for (let end = 1000; end < code.length; end += 1000) {
    grown?.read(`${code.slice(0, end)}\n`);
  }

  expect(grown?.read(code)).toEqual(runs);
  const tokens = runs.flatMap((run) => run.tokens);
  expect(tokens.map(({ text }) => text).join('')).toBe(code);
  expect(tokens.filter(({ role }) => role !== undefined).length).toBeLessThan(10_100);
});

it('knows no colours for another language', () => {
  expect(scanOf('constructor')).toBeUndefined();
});

it('keeps every character, whatever is left open', () => {
  for (const code of ['"a\\', '`a${', '/* a', '{{ a', "'''a", '$', '<<E\na']) {
    for (const language of [
      'sh',
      'yaml',
      'json',
      'ts',
      'go',
      'python',
      'sql',
      'docker',
      'tf',
      'ini',
      'diff',
    ]) {
      const runs = scanOf(language)?.read(code) ?? [];
      expect(runs.flatMap(({ tokens }) => tokens.map(({ text }) => text)).join('')).toBe(code);
    }
  }
});

it('reads code that grows as it reads the whole, and keeps the runs that are done', () => {
  const code = 'const a = `x\n${b}`; // c\n/* d\ne */ f(1);\n'.repeat(12);
  const scan = scanOf('ts');
  let first: Run | undefined;
  for (let end = 1; end <= code.length; end += 1) {
    const runs = scan?.read(code.slice(0, end)) ?? [];
    expect(show(runs)).toBe(colour('ts', code.slice(0, end)));
    if (runs.length > 2) {
      first ??= runs[0];
      expect(runs[0]).toBe(first);
    }
  }

  expect(first).toBeDefined();
});
