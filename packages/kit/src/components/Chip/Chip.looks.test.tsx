import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Chip } from './Chip';

// What a static chip can look like beyond text: a size, a glyph, the code face, a cut in the middle, a tip of its own and the neutral tone. jsdom has no layout: what is asserted is the structure and the signals.

const chipOf = (container: HTMLElement): HTMLElement => {
  const chip = container.firstElementChild;
  if (!(chip instanceof HTMLElement)) {
    throw new TypeError('no chip');
  }

  return chip;
};

describe('a static chip with looks', () => {
  it('is a row of flex items with the glyph first, which is decorative, and the text in a piece of its own that gives way with an ellipsis', () => {
    const { container } = render(<Chip icon="lock">RO</Chip>);
    const chip = chipOf(container);
    expect(chip.firstElementChild?.tagName.toLowerCase()).toBe('svg');
    expect(chip.querySelector('span')?.textContent).toBe('RO');
  });

  it('marks its size, its code face and its tone for the stylesheet', () => {
    const { container } = render(
      <Chip size="small" mono tone="neutral">
        /var/lib
      </Chip>,
    );
    const chip = chipOf(container);
    expect([
      chip.getAttribute('data-ov-size'),
      chip.getAttribute('data-ov-mono'),
      chip.getAttribute('data-ov-tone'),
    ]).toEqual(['small', 'true', 'neutral']);
  });

  it('cuts in the middle when it is asked to, and keeps the tail it is given whole', () => {
    const { container } = render(
      <Chip cut="middle" tail={6}>
        report-renderer-7d8c6f49b-7x5nx
      </Chip>,
    );
    const halves = Array.from(container.querySelectorAll('[data-ov-text]'), (half) =>
      half.getAttribute('data-ov-text'),
    );
    expect(halves).toEqual(['report-renderer-7d8c6f49b', '-7x5nx']);
  });

  it('puts its tip on the chip and on its clipping text, whose hover the host reads first', () => {
    const { container } = render(
      <Chip cut="middle" tip="Document report">
        quarterly-report-7x5nx
      </Chip>,
    );
    expect(
      Array.from(container.querySelectorAll('[data-ov-tip]'), (element) =>
        element.getAttribute('data-ov-tip'),
      ),
    ).toEqual(['Document report', 'Document report']);
  });

  it('puts its tip on the chip and on its text when the text is cut at its end, so a hover on the text shows the tip', () => {
    const { container } = render(
      <Chip size="small" tip="Read-only">
        RO
      </Chip>,
    );
    expect(
      Array.from(container.querySelectorAll('[data-ov-tip]'), (element) =>
        element.getAttribute('data-ov-tip'),
      ),
    ).toEqual(['Read-only', 'Read-only']);
    expect(container.querySelector('[data-ov-clip]')).toBeNull();
  });

  it('shows a text that is cut at its end whole while it is cut, when the chip has no tip of its own', () => {
    const { container } = render(<Chip size="small">A phrase that is longer than the room</Chip>);
    expect(chipOf(container).hasAttribute('data-ov-tip')).toBe(false);
    expect(container.querySelector('[data-ov-clip]')?.textContent).toBe(
      'A phrase that is longer than the room',
    );
  });

  it('holds text alone in a piece of its own too, which is shown whole while it is cut', () => {
    const { container } = render(<Chip>Plain</Chip>);
    const chip = chipOf(container);
    expect(chip.childElementCount).toBe(1);
    expect(chip.querySelector('[data-ov-clip]')?.textContent).toBe('Plain');
  });
});
