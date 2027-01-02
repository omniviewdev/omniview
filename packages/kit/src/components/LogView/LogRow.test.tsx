// What a row draws of the places that stand out in its line.
import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type { LineEntry } from '../../log/types';
import { LogRow } from './LogRow';
import { LogWrappedRow } from './LogWrappedRow';

afterEach(cleanup);

const TEXT = '{"level":"warn","msg":"one <line> \\"quoted\\" é"}';
const SPANS = 'ABHAHBABHAGIABHAFBABHZBH';
const line = (over: Partial<LineEntry> = {}): LineEntry => ({
  kind: 'line',
  n: 1,
  seq: 1,
  source: '',
  timestamp: '',
  text: TEXT,
  level: 'warn',
  spans: SPANS,
  ...over,
});
const shared = {
  id: 'row',
  position: 2,
  selected: false,
  current: false,
  sourceColumn: false,
  timeColumn: true,
  levelColumn: true,
  source: undefined,
  timestamps: 'utc',
} as const;
const cell = (view: { readonly container: HTMLElement }) =>
  view.container.querySelector('[data-ov-selectable]')!;
/** The pieces of the text: what each is, and its text. */
const pieces = (of: Element) =>
  [...of.childNodes].map((node) =>
    node instanceof HTMLElement
      ? `${node.dataset.ovSyntax ?? node.dataset.ovHue ?? ''}${node.dataset.ovMark === undefined ? '' : `+${node.dataset.ovMark}`}|${node.textContent}`
      : `|${node.textContent ?? ''}`,
  );

describe('the text of a row', () => {
  it('has an element for each place that stands out, and none for the rest', () => {
    const text = cell(render(<LogRow {...shared} entry={line()} pattern={undefined} />));
    expect(pieces(text)).toEqual([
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
    expect(text.textContent).toBe(TEXT);
  });

  it('is bare text, in no element of its own, where nothing stands out', () => {
    const text = cell(
      render(<LogRow {...shared} entry={line({ spans: undefined })} pattern={undefined} />),
    );
    expect(pieces(text)).toEqual([`|${TEXT}`]);
  });

  it('is text whatever it looks like, in a place and outside of one', () => {
    const markup = '<img src=x onerror=alert(1)>';
    const view = render(
      <LogRow {...shared} entry={line({ text: markup, spans: 'AcB' })} pattern={undefined} />,
    );
    expect(pieces(cell(view))).toEqual([`key|${markup}`]);
    expect(view.container.querySelector('img')).toBeNull();
  });

  it('keeps its colors under the marks of a search', () => {
    const text = cell(
      render(
        <LogRow
          {...shared}
          entry={line({ text: 'took=12ms', spans: 'AEBABHAED' })}
          pattern={/=12/g}
          current
        />,
      ),
    );
    expect(pieces(text)).toEqual([
      'key|took',
      'operator+current|=',
      'number+current|12',
      'number|ms',
    ]);
  });

  it('draws the color that its writer chose', () => {
    const text = cell(
      render(
        <LogRow {...shared} entry={line({ text: 'ok done', spans: 'ACU' })} pattern={undefined} />,
      ),
    );
    expect(pieces(text)).toEqual(['green|ok', '| done']);
  });

  it('is colored up to where a wrapped line is cut', () => {
    const text = cell(
      render(
        <LogWrappedRow
          {...shared}
          entry={line()}
          pattern={undefined}
          active={false}
          height={24}
          rows={1}
          control="more"
          refused={false}
          cut={5}
          measure={false}
        />,
      ),
    );
    expect(pieces(text)).toEqual(['operator|{', 'key|"lev']);
  });
});
