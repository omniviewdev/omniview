import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { AccessChip, type AccessMode } from './AccessChip';
import * as examples from './AccessChip.examples';

// How a thing is opened, as a chip: the code the eye reads, and the words a screen reader and the tip say. jsdom has no layout: what is asserted is the structure and the words, and the stylesheet's rules are read from the file.

const MODES: ReadonlyArray<readonly [AccessMode, string, string]> = [
  ['read-only', 'RO', 'Read-only'],
  ['write-only', 'WO', 'Write-only'],
  ['read-write', 'RW', 'Read and write'],
];

describe('AccessChip', () => {
  it.each(MODES)('draws %s as %s, and a screen reader and the tip say %s', (mode, code, words) => {
    render(<AccessChip mode={mode} />);
    const chip = screen.getByRole('img', { name: words });
    expect(chip.textContent).toBe(code);
    expect(chip.getAttribute('data-ov-tip')).toBe(words);
    expect(chip.getAttribute('data-ov-mode')).toBe(mode);
  });

  it('draws the lock for read access alone, so a read-only mount is never colour or letters alone', () => {
    const drawn = Object.fromEntries(
      MODES.map(([mode]) => {
        const { container, unmount } = render(<AccessChip mode={mode} />);
        const lock = container.querySelector('svg') !== null;
        unmount();
        return [mode, lock];
      }),
    );
    expect(drawn).toEqual({ 'read-only': true, 'write-only': false, 'read-write': false });
  });

  it('is the small chip with the neutral edge and no tone of a state', () => {
    const { container } = render(<AccessChip mode="read-write" />);
    const chip = container.querySelector('[data-ov-shape="static"]');
    expect(chip?.getAttribute('data-ov-size')).toBe('small');
    expect(chip?.getAttribute('data-ov-tone')).toBe('neutral');
  });

  it('passes data attributes through to the box the words are on', () => {
    render(<AccessChip mode="read-write" data-testid="mode" />);
    expect(screen.getByTestId('mode').getAttribute('data-ov-part')).toBe('access-chip');
  });
});

describe('the examples', () => {
  it.each(Object.entries(examples))('draws %s', (_name, Example) => {
    const { container, unmount } = render(<Example />);
    expect(container.querySelectorAll('[data-ov-part="access-chip"]').length).toBeGreaterThan(0);
    unmount();
  });
});
