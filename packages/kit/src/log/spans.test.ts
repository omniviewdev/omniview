// The places to color of a line, as the host writes them and a row reads them. What the host writes is pinned by its own golden (backend/pkg/signals/desktop/testdata/log_payloads.json), from which the first line here is.
import { describe, expect, it } from 'vitest';
import { paintedRuns, SpanWriter, writerColor } from './spans';

const ROW = '{"level":"warn","msg":"one <line> \\"quoted\\" é"}';
const ROW_SPANS = 'ABHAHBABHAGIABHAFBABHZBH';
/** The runs in one line: the text of each, and what it is before it. */
const said = (text: string, spans: string | undefined) =>
  paintedRuns(text, spans).map(
    ({ text: run, syntax, hue, bold }) =>
      `${[syntax, hue, bold === true ? 'bold' : undefined].filter((word) => word !== undefined).join(' ')}|${run}`,
  );

describe('the runs of a line', () => {
  it('are the places that the host found, and the text between them', () => {
    expect(said(ROW, ROW_SPANS)).toEqual([
      'operator|{',
      'key|"level"',
      'operator|:',
      'level|"warn"',
      'operator|,',
      'key|"msg"',
      'operator|:',
      '|"one <line> \\"quoted\\" é"',
      'operator|}',
    ]);
    expect(said('ok took=12ms', 'ACUBEBABHAED')).toEqual([
      'green|ok',
      '| ',
      'key|took',
      'operator|=',
      'number|12ms',
    ]);
  });

  it('are one run without paint for a line that has no place', () => {
    expect(paintedRuns('plain', undefined)).toEqual([{ text: 'plain' }]);
    expect(paintedRuns('', undefined)).toEqual([]);
  });

  it('add up to the text that is drawn, where that is the start of the line and where the places do not fit it', () => {
    for (let cut = 0; cut <= ROW.length; cut += 1) {
      const text = ROW.slice(0, cut);
      expect(
        paintedRuns(text, ROW_SPANS)
          .map((run) => run.text)
          .join(''),
      ).toBe(text);
    }

    expect(said('ab', '!!')).toEqual(['|ab']);
    expect(said('ab', 'AB/f')).toEqual(['|a', '|b']);
  });

  it('say each color of a terminal that a writer can choose, and the weight', () => {
    const write = (bold: boolean, terminal: number | undefined) => {
      const spans = new SpanWriter();
      spans.add(1, writerColor(bold, terminal));
      return spans.end();
    };

    expect(
      Array.from({ length: 16 }, (_, color) => paintedRuns('x', write(false, color))[0]?.hue),
    ).toEqual([
      undefined,
      'red',
      'green',
      'amber',
      'blue',
      'purple',
      'cyan',
      undefined,
      'gray',
      'bright-red',
      'bright-green',
      'bright-amber',
      'bright-blue',
      'bright-purple',
      'bright-cyan',
      undefined,
    ]);
    expect(said('x', write(true, undefined))).toEqual(['bold|x']);
    expect(said('x', write(true, 9))).toEqual(['bright-red bold|x']);
  });

  it('reads back what was written, of any length, with neighbors of one color as one', () => {
    const spans = new SpanWriter();
    spans.add(40, 0);
    spans.add(33, 1);
    spans.add(0, 2);
    spans.add(1000, 1);
    spans.add(3, 0);
    spans.add(4, 3);
    spans.add(9, 0);
    const text = 'a'.repeat(1089);
    expect(paintedRuns(text, spans.end()).map((run) => [run.syntax, run.text.length])).toEqual([
      [undefined, 40],
      ['key', 1033],
      [undefined, 3],
      ['number', 4],
      [undefined, 9],
    ]);
    expect(new SpanWriter().end()).toBeUndefined();
  });
});
