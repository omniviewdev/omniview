import { expect, it } from 'vitest';
import { MarkdownDocument } from '../engine/document';
import { createAddresses } from './addresses';
import { takesFocus } from './focusable';

it.each([
  ['words', 'a *b*', false],
  ['a link', '[a](https://a.test)', true],
  ['a link that is only words', '[a](b.md) [c](javascript:d)', false],
  ['a bare address', 'see https://a.test', true],
  ['a link by its name', '[a]\n\n[a]: https://a.test', true],
  ['a name that leads nowhere', '[a]\n\n[a]: b', false],
  ['a link to a heading', '[a](#b)\n\n# b', true],
  ['a link to nothing', '[a](#b)', false],
  ['an HTML link', '<p><a class="c" href="https://a.test">a</a></p>', true],
  ['code', '```\na\n```', true],
  ['a table', '| a |\n| - |', true],
  ['what opens', '<details><summary>a</summary></details>', true],
])('knows whether the Tab key stops in %s', (_name, source, expected) => {
  const document = new MarkdownDocument();
  const { groups } = document.read(source, false);
  const addresses = createAddresses({});
  expect(groups.some((group) => takesFocus(group, document, addresses))).toBe(expected);
});
