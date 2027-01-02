// A line as its producer wrote it, for a feed that no engine stands behind: its escapes, the colors that they chose, and its level.
import { describe, expect, it } from 'vitest';
import { readPlainLine } from './plainLine';
import { paintedRuns } from './spans';
import type { LogFeedLine } from './types';

const ESC = '\u001B';
const read = (text: string, over: Partial<LogFeedLine> = {}) =>
  readPlainLine({ seq: 1, source: '', timestamp: '', text, level: undefined, ...over });
/** The runs of the line with what its writer chose, written as `hue*text` where it is bold and `hue:text` where not. */
const painted = (text: string) => {
  const line = read(text);
  return paintedRuns(line.text, line.spans).map(({ text: run, hue, bold }) =>
    hue === undefined && bold !== true ? run : `${hue ?? ''}${bold === true ? '*' : ':'}${run}`,
  );
};

describe('a line as it was written', () => {
  it('is itself where it has no escape', () => {
    expect(read('hello world')).toEqual({
      seq: 1,
      source: '',
      timestamp: '',
      text: 'hello world',
      level: undefined,
    });
  });

  it.each([
    [
      `${ESC}[31mred${ESC}[0m then ${ESC}[1;92mgreen${ESC}[22m light`,
      ['red:red', ' then ', 'bright-green*green', 'bright-green: light'],
    ],
    [`a ${ESC}[1mbold${ESC}[m b`, ['a ', '*bold', ' b']],
    [`${ESC}[33mwarn${ESC}[39m rest`, ['amber:warn', ' rest']],
    [`${ESC}[31ma${ESC}[31mb`, ['red:ab']],
    [
      `${ESC}[38;5;1mpalette${ESC}[38;5;200mpink${ESC}[38;2;204;0;0mtrue${ESC}[0m`,
      ['red:palette', 'pinktrue'],
    ],
    [`${ESC}[48;5;1;32mgreen on red${ESC}[0m`, ['green:green on red']],
    [`${ESC}[3;4;9;2;41mstyles that are not drawn${ESC}[0m`, ['styles that are not drawn']],
  ])('has the colors that its writer chose: %j', (text, runs) => {
    expect(painted(text)).toEqual(runs);
  });

  it.each([
    ['a cursor', `${ESC}[2K${ESC}[1Gtext${ESC}[?25h`, 'text'],
    ['a link', `${ESC}]8;;https://a.b${ESC}\\text${ESC}]8;;\u0007`, 'text'],
    ['a character set', `${ESC}(Btext`, 'text'],
    ['one that is cut off', `text${ESC}[31`, 'text'],
    ['a lone one', `text${ESC}`, 'text'],
  ])('has no escape of %s', (_, text, plain) => {
    expect(read(text)).toMatchObject({ text: plain, spans: undefined });
  });

  it('says the level that its text says, through the escapes, unless its producer gave one', () => {
    expect(read(`${ESC}[31mERROR${ESC}[0m failed`).level).toBe('error');
    expect(read('level=warn msg=x').level).toBe('warn');
    expect(read('level=warn msg=x', { level: 'info' }).level).toBe('info');
    expect(read('a joined: its latest 3 lines follow', { marker: true }).level).toBeUndefined();
  });

  it('is read in time that grows with its length, whatever it holds', () => {
    const text = `${ESC}[`.repeat(50_000) + `${ESC}]`.repeat(50_000);
    expect(read(text).text).toBe('');
  });
});
