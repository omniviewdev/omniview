import { describe, expect, it } from 'vitest';
import { CLIP_MARK, clipCell, clipText } from './sectionClip';

// A length is never a reason to refuse what a detail page is given: the host clips it to the limit of its member and says so with a mark. What is not clipped is the shape.

describe('clipText', () => {
  it('leaves a text within its limit as it is, and cuts one over it to the limit with the mark in the last place', () => {
    expect(clipText('abc', 3)).toBe('abc');
    const clipped = clipText('x'.repeat(600), 512);
    expect(clipped).toHaveLength(512);
    expect(clipped.endsWith(CLIP_MARK)).toBe(true);
    expect(clipped.startsWith('x'.repeat(511))).toBe(true);
  });

  it('keeps the end it is told to keep, behind the mark', () => {
    const clipped = clipText(`${'a'.repeat(50)}TAIL`, 20, 4);
    expect(clipped).toHaveLength(20);
    expect(clipped).toBe(`${'a'.repeat(15)}${CLIP_MARK}TAIL`);
  });

  it('never cuts a pair of units in two', () => {
    const clipped = clipText('😀'.repeat(20), 11);
    expect(clipped).toBe(`${'😀'.repeat(5)}${CLIP_MARK}`);
    expect(clipText('😀'.repeat(20), 12, 2)).toBe(`${'😀'.repeat(4)}${CLIP_MARK}😀`);
  });
});

describe('clipCell', () => {
  it('clips the text and the tip of a text cell, each to its own limit, and keeps what it is', () => {
    const clipped = clipCell(
      { kind: 'text', text: 'a'.repeat(600), tip: 'b'.repeat(600), mono: true },
      0,
    );

    expect(clipped).toMatchObject({ kind: 'text', mono: true });
    expect(clipped).toEqual({
      kind: 'text',
      mono: true,
      text: `${'a'.repeat(511)}${CLIP_MARK}`,
      tip: `${'b'.repeat(511)}${CLIP_MARK}`,
    });
  });

  it('keeps the status and its word when only its tip is too long', () => {
    expect(
      clipCell({ kind: 'status', label: 'Failed', role: 'error', tip: 'm'.repeat(600) }, 0),
    ).toEqual({
      kind: 'status',
      label: 'Failed',
      role: 'error',
      tip: `${'m'.repeat(511)}${CLIP_MARK}`,
    });
    expect(clipCell({ kind: 'status', label: 'w'.repeat(200), role: 'error' }, 0)).toMatchObject({
      label: `${'w'.repeat(127)}${CLIP_MARK}`,
    });
  });

  it('keeps the first 63 tags of more than 64 and says how many it left out as one more tag', () => {
    const items = Array.from({ length: 80 }, (_, i) => ({ text: `t${String(i)}` }));
    const clipped = clipCell({ kind: 'tags', items }, 0) as {
      items: ReadonlyArray<{ text: string }>;
    };

    expect(clipped.items).toHaveLength(64);
    expect(clipped.items[62]).toEqual({ text: 't62' });
    expect(clipped.items[63]).toEqual({ text: '17 more' });
  });

  it('clips the text and the value of a tag, and drops an empty value: an empty member is no member', () => {
    const clipped = clipCell(
      {
        kind: 'tags',
        items: [
          { text: 'k'.repeat(200), value: 'v'.repeat(200) },
          { text: 'app', value: '' },
        ],
      },
      0,
    ) as { items: ReadonlyArray<Record<string, unknown>> };

    expect(clipped.items[0]).toEqual({
      text: `${'k'.repeat(127)}${CLIP_MARK}`,
      value: `${'v'.repeat(127)}${CLIP_MARK}`,
    });
    expect(clipped.items[1]).toEqual({ text: 'app' });
  });

  it('keeps the tail of a text cell in a column that says so', () => {
    expect(clipCell({ kind: 'text', text: `${'p'.repeat(600)}/last` }, 5)).toMatchObject({
      text: `${'p'.repeat(506)}${CLIP_MARK}/last`,
    });
  });

  it('is the same object when nothing is over a limit, and leaves a wrong shape for admission to refuse', () => {
    const fine = { kind: 'text', text: 'a' };
    expect(clipCell(fine, 0)).toBe(fine);
    expect(clipCell({ kind: 'text', text: 5 }, 0)).toEqual({ kind: 'text', text: 5 });
    expect(clipCell('text', 0)).toBe('text');
    expect(clipCell({ kind: 'nothing', text: 'x'.repeat(600) }, 0)).toEqual({
      kind: 'nothing',
      text: 'x'.repeat(600),
    });
  });
});
