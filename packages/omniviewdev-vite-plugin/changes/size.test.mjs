// What may enter the repository: the pure rules here, the command in changes.test.mjs.
import assert from 'node:assert/strict';
import { test } from 'node:test';

import { judge, pathLines, quoted } from './size.mjs';

const KB = 1024;
const text = Buffer.from('plain text');
const binary = Buffer.from([1, 0, 2, 0]);
const elf = Buffer.from([0x7f, 0x45, 0x4c, 0x46, 0, 0]);

test('text and a small picture are fine', () => {
  assert.deepEqual(
    judge([
      { path: 'a.go', size: 400 * KB, content: text },
      { path: 'docs/a.webp', size: 90 * KB, content: binary },
      { path: 'pnpm-lock.yaml', size: 900 * KB, was: 890 * KB, content: text },
    ]),
    [],
  );
});

test('pictures and other binary files count together, whatever they are called', () => {
  const [problem, ...rest] = judge([
    { path: 'proof/a.png', size: 60 * KB },
    { path: 'proof/b', size: 50 * KB, content: binary },
  ]);
  assert.equal(rest.length, 0);
  assert.match(problem, /110 KB .*100 KB at most.*proof\/a\.png \(60 KB\)/);
  assert.match(problem, /Proof for a reviewer/);
});

test('a compiled program is found without an extension, and a package by its name', () => {
  assert.match(
    judge([{ path: 'plugins/x/main', size: 50 * KB, content: elf }])[0],
    /compiled program/,
  );
  assert.match(judge([{ path: 'x.tgz', size: 200 * KB }])[0], /package or a video/);
  assert.deepEqual(judge([{ path: 'testdata/x.tgz', size: 2 * KB }]), []);
});

test('a large new text file is refused, and one with a written reason is not', () => {
  const files = [{ path: 'corpus.json', size: 600 * KB, content: text }];
  assert.match(judge(files)[0], /600 KB of new text: 512 KB at most/);
  assert.deepEqual(judge(files, { 'corpus.json': 'compared byte for byte' }), []);
});

test('no way round: many small files, a picture written as text, text added to a file, text in many files', () => {
  const small = Array.from({ length: 20 }, (_, i) => ({
    path: `data/${i}.dat`,
    size: 31 * KB,
    content: binary,
  }));
  assert.match(judge(small)[0], /620 KB of pictures and other binary files/);
  const encoded = Buffer.from(
    `<svg><image href="data:image/png;base64,${'iVBORw0K'.repeat(20_000)}"/></svg>`,
  );
  assert.match(
    judge([{ path: 'a.svg', size: encoded.length, content: encoded }])[0],
    /a\.svg \(156 KB\)/,
  );
  assert.match(
    judge([{ path: 'a.md', size: 900 * KB, was: 10 * KB, content: text }])[0],
    /890 KB of new text/,
  );
  const many = small.map(({ path }) => ({ path, size: 400 * KB, content: text }));
  assert.match(judge(many)[0], /8000 KB of text in all: 2048 KB at most/);
  assert.deepEqual(
    judge(many, {}, 7000 * KB),
    [],
    'text that only moves between files is no more text',
  );
});

test('what a message tells to run works for any name', () => {
  assert.equal(quoted('docs/a.png'), 'docs/a.png');
  assert.equal(quoted("my proof/it's.png"), `'my proof/it'\\''s.png'`);
  assert.equal(quoted('a\n::error::b'), "'a?::error::b'");
  assert.equal(quoted('-x.go'), "'-x.go'");
  const [problem] = judge([{ path: 'my proof/a b.png', size: 200 * KB, content: binary }]);
  assert.match(problem, /mv 'my proof\/a b\.png' ~\//);
});

test('a long list of paths is told by its first ones', () => {
  const paths = Array.from({ length: 12 }, (_, at) => `a${at}`);
  assert.equal(pathLines(paths).split('\n').length, 12);
  const long = pathLines([...paths, 'b', 'c']).split('\n');
  assert.equal(long.length, 11);
  assert.equal(long[0], '  a0');
  assert.equal(long.at(-1), '  and 4 more');
});
