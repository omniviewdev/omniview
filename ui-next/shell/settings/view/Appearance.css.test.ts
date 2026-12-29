import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { expect, it } from 'vitest';
import { declarationsOf } from '../../../../packages/kit/scripts/cssRules.ts';

const sheet = async (name: string) =>
  readFile(path.join(import.meta.dirname, `${name}.module.css`), 'utf8');

// jsdom lays nothing out: the rules that line up the page's parts are read as text.

it('stands the label of the theme picker on its first line', async () => {
  const css = await sheet('ThemePicker');
  const label = declarationsOf(
    css,
    "[data-ov-layout='aligned']:has(> .picker) > [data-ov-part='label']",
  );
  expect(label['align-self']).toBe('start');
  expect(label['padding-block-start']).toBe(
    declarationsOf(css, "[data-ov-layout='aligned'] > .picker")['padding-block-start'],
  );
});

it('stands the commands of a group in the column of its controls', async () => {
  const css = await sheet('Page');
  expect(declarationsOf(css, '.action::before').flex).toBe('0 1 var(--ov-settings-label-col)');
  expect(declarationsOf(css, '.action').gap).toBe('var(--ov-spacing-8)');
});
