// What may enter the repository: the pure rules here, the command in changes.test.mjs.
import assert from 'node:assert/strict';
import { test } from 'node:test';

import { judge } from './size.mjs';

const KB = 1024;
const text = Buffer.from('plain text');
const binary = Buffer.from([1, 0, 2, 0]);
const elf = Buffer.from([0x7f, 0x45, 0x4c, 0x46, 0, 0]);

test('text and a small picture are fine', () => {
  assert.deepEqual(
    judge([
      { path: 'a.go', size: 400 * KB, added: true, head: text },
      { path: 'docs/a.webp', size: 90 * KB, added: true },
      { path: 'pnpm-lock.yaml', size: 900 * KB, added: false, head: text },
    ]),
    [],
  );
});

test('pictures and other binary files count together, whatever they are called', () => {
  const [problem, ...rest] = judge([
    { path: 'proof/a.png', size: 60 * KB, added: true },
    { path: 'proof/b', size: 50 * KB, added: true, head: binary },
  ]);
  assert.equal(rest.length, 0);
  assert.match(problem, /110 KB .*100 KB at most.*proof\/a\.png \(60 KB\)/);
  assert.match(problem, /Proof for a reviewer/);
});

test('a compiled program is found without an extension, and a package by its name', () => {
  assert.match(
    judge([{ path: 'plugins/x/main', size: 50 * KB, head: elf }])[0],
    /compiled program/,
  );
  assert.match(judge([{ path: 'x.tgz', size: 200 * KB }])[0], /package or a video/);
  assert.deepEqual(judge([{ path: 'testdata/x.tgz', size: 2 * KB }]), []);
});

test('a large new text file is refused, and one with a written reason is not', () => {
  const files = [{ path: 'corpus.json', size: 600 * KB, added: true, head: text }];
  assert.match(judge(files)[0], /600 KB of new text: 512 KB at most/);
  assert.deepEqual(judge(files, { 'corpus.json': 'compared byte for byte' }), []);
});
