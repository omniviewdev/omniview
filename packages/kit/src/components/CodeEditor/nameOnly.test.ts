import type { languages } from 'monaco-editor/esm/vs/editor/editor.api.js';
import { expect, it, vi } from 'vitest';
import { nameOnly } from './nameOnly';

vi.mock('monaco-editor/esm/vs/editor/editor.api.js', () => ({
  languages: { CompletionItemKind: { Class: 5, Module: 8, Property: 9, Value: 13 } },
}));

const item = (insertText: string, kind = 9): languages.CompletionItem => ({
  label: '',
  insertText,
  kind,
  range: { startLineNumber: 1, startColumn: 1, endLineNumber: 1, endColumn: 1 },
});

it.each([
  ['level: high', 'level: '],
  ['size: ${1:5}', 'size: '],
  ['password: ', 'password: '],
  ['auth:\n  method: ${1:basic}\n  size: ${2:5}', 'auth:\n  '],
  ['list:\r\n    - ', 'list:\r\n    '],
  ['- name: ${1:x}', '- name: '],
  ['"a: b": high', '"a: b": '],
  ['example.com/a:b: high', 'example.com/a:b: '],
  ['no name', 'no name'],
])('of %o a name leaves %o', (text, left) => {
  expect(nameOnly(item(text))?.insertText).toBe(left);
});

it('leaves a value that was chosen as it is', () => {
  expect(nameOnly(item('level: high', 13))?.insertText).toBe('level: high');
  expect(nameOnly(item('a: 1', 8))?.insertText).toBe('a: 1');
});

it('has no row that writes a whole group, and begins an item of a list without its names', () => {
  expect(nameOnly(item('method: ${1:basic}\nsize: ${2:5}', 5))).toBeUndefined();
  expect(nameOnly(item('- method: ${1:basic}\n  size: ${2:5}', 8))?.insertText).toBe('- ');
});
