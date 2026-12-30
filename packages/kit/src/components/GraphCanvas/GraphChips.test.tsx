import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { GraphChips } from './GraphChips';
import type { GraphChip } from './types';

afterEach(cleanup);

// The third line of a card draws the chips that it has room for, each whole (cut at fourteen characters, never by the layout), and "+N" for the rest. Nothing measures the DOM: the room is worked out from the characters, so the
// same chips are drawn the same in every browser and in jsdom, and the tests ask what the person sees (which chips, in which order, and what is counted) and how that follows the room, not what a character is taken to be.

/** A card's line: its 184 units less the padding and the edge on both sides. */
const LINE = 166;

const named = (...words: readonly string[]): readonly GraphChip[] =>
  words.map((word, index) => ({ id: `chip-${String(index)}`, text: word }));

function draw(chips: readonly GraphChip[], room = LINE) {
  const { container } = render(<GraphChips chips={chips} room={room} />);
  const row = container.querySelector('[data-ov-part="chips"]');
  const shown = [...container.querySelectorAll('[data-ov-part="chip"]')].map(
    (chip) => chip.textContent,
  );
  const more = container.querySelector('[data-ov-part="chips-more"]')?.textContent;
  cleanup();
  return { row, shown, more };
}

/** The least room that draws `count` of the chips, searched by whole units. */
function leastRoom(chips: readonly GraphChip[], count: number): number {
  for (let room = 0; room < 1_000; room += 1) {
    if (draw(chips, room).shown.length >= count) {
      return room;
    }
  }

  throw new Error(`no room draws ${String(count)} chips`);
}

describe('the chips of a card', () => {
  it('draws the first three short ones, in order, and counts the rest', () => {
    expect(draw(named('3', '12 d', 'ok'))).toMatchObject({
      shown: ['3', '12 d', 'ok'],
      more: undefined,
    });
    expect(draw(named('3', '12 d', 'ok', 'a', 'b'))).toMatchObject({
      shown: ['3', '12 d', 'ok'],
      more: '+2',
    });
  });

  it('draws no more of them than the line has room for, each whole, and counts what it left out', () => {
    const chips = named(
      'Bandwidth accepted during backfill',
      'Regional flags are on',
      'Cold path ahead of us',
      'Work queued',
      'Shared owner',
    );
    // Two of these do not share a line of 166 units: the rest would be cut by the layout, and none is.
    expect(draw(chips)).toMatchObject({ shown: ['Bandwidth acc…'], more: '+4' });
  });

  it('never leaves a chip out to make room for a later one', () => {
    const { shown, more } = draw(
      named('Bandwidth accepted during backfill', 'Regional flags are on', '1'),
    );
    expect(shown).toEqual(['Bandwidth acc…']);
    expect(more).toBe('+2');
  });

  it('draws the first chip, cut only at its fourteen characters, however narrow the line is', () => {
    expect(draw(named('Bandwidth accepted during backfill', '1'), 10)).toMatchObject({
      shown: ['Bandwidth acc…'],
      more: '+1',
    });
  });

  it('draws more of them as the line grows, to three and no more', () => {
    const chips = named(
      'Bandwidth accepted during backfill',
      'Regional flags are on',
      'Cold path ahead of us',
      'Work queued',
      'Shared owner',
    );
    const counts = [0, 40, 80, 120, 160, 200, 240, 280, 320, 400].map(
      (room) => draw(chips, room).shown.length,
    );
    expect(counts).toEqual([...counts].sort((a, b) => a - b));
    expect(Math.max(...counts)).toBe(3);
    expect(counts[0]).toBe(1);
  });

  it('keeps room for the count of what it leaves out', () => {
    const three = named('Bandwidth', 'Cold path', 'Work queue');
    const room = leastRoom(three, 3);
    expect(draw(three, room).more).toBeUndefined();
    // A fourth chip has to be counted, and the count takes room the third chip was using.
    expect(draw([...three, ...named('Shared owner')], room).shown).toHaveLength(2);
  });

  it('takes the glyph of a chip into account', () => {
    const words = ['Bandwidth', 'Cold path'] as const;
    const plain = words.map((text, index): GraphChip => ({ id: `chip-${String(index)}`, text }));
    const glyphs = plain.map((chip): GraphChip => ({ ...chip, icon: 'clock' }));
    expect(leastRoom(glyphs, 2)).toBeGreaterThan(leastRoom(plain, 2));
    expect(draw(glyphs, leastRoom(plain, 2)).shown).toHaveLength(1);
  });

  it('is hidden from assistive technology, which reads every chip in the name of the card', () => {
    expect(draw(named('3', '12 d')).row?.getAttribute('aria-hidden')).toBe('true');
  });
});
