// The rules of the dialog's footer that no layout test of jsdom can see. What the footer says of the choice ("30 of 90 selected, 20 stream, 10 more match (limit 20)", and before it that the changes in the dialog are not
// applied) is the words a person decides by: the first real run of LOGS-MS (evidence 10-c-picker-limit-40-draft) read "10 more match (limi…" because the summary was one line that cut what it did not fit. The summary
// shares its line with the buttons of the selection and takes what they leave; what does not fit goes on the lines after it, and nothing of it is hidden.
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import postcss from 'postcss';
import { describe, expect, it } from 'vitest';

const css = await readFile(path.join(import.meta.dirname, 'PagedPicker.module.css'), 'utf8');
const declarationsOf = (selector: string) => {
  const declarations: Record<string, string> = {};
  postcss.parse(css).walkRules(selector, (rule) => {
    rule.walkDecls((declaration) => {
      declarations[declaration.prop] = declaration.value;
    });
  });
  return declarations;
};

describe('the summary of the footer of the picker', () => {
  it('wraps onto the next line and cuts nothing: no ellipsis, no hidden overflow, no line that never breaks', () => {
    const summary = declarationsOf('.summary');
    expect(summary['white-space']).not.toBe('nowrap');
    expect(summary['text-overflow']).toBeUndefined();
    expect(summary.overflow).toBeUndefined();
  });

  it('breaks a word that is longer than the line, so that a long word cannot push the buttons out of the dialog', () => {
    expect(declarationsOf('.summary')['overflow-wrap']).toBe('anywhere');
  });
});
