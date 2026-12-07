import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import type { ComponentType, ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { AccessChip, type AccessChipProps, type AccessMode } from './AccessChip';
import * as examples from './AccessChip.examples';

const MODES: ReadonlyArray<readonly [AccessMode, string, string]> = [
  ['read-only', 'RO', 'Read only'],
  ['write-only', 'WO', 'Write only'],
  ['read-write', 'RW', 'Read and write'],
];

describe('AccessChip', () => {
  for (const [mode, code, words] of MODES) {
    it(`${mode}: draws ${code}, says "${words}" to a screen reader and in the tip, and is no control`, () => {
      const { container } = render(<AccessChip mode={mode} />);
      const chip = container.firstElementChild as HTMLElement;
      expect(chip.tagName).toBe('SPAN');
      expect(chip).toHaveProperty('dataset.ovPart', 'access-chip');
      expect(chip).toHaveProperty('dataset.ovMode', mode);
      expect(chip.getAttribute('data-ov-tip')).toBe(words);
      for (const attribute of ['role', 'tabindex', 'title', 'style', 'aria-label']) {
        expect(chip.hasAttribute(attribute), attribute).toBe(false);
      }

      // the code is for the eye, hidden from assistive technology; the words are for the ear and are not
      const drawn = screen.getByText(code);
      expect(drawn.getAttribute('aria-hidden')).toBe('true');
      const spoken = screen.getByText(words);
      expect(spoken.hasAttribute('aria-hidden')).toBe(false);
      expect(chip.querySelector('button, a, input, [title]')).toBeNull();
    });
  }

  it('draws the lock for read access alone, and no glyph for a write', () => {
    for (const [mode] of MODES) {
      const { container, unmount } = render(<AccessChip mode={mode} />);
      const glyphs = container.querySelectorAll('svg');
      expect(glyphs.length, mode).toBe(mode === 'read-only' ? 1 : 0);
      if (mode === 'read-only') {
        expect(glyphs[0]?.getAttribute('data-ov-glyph')).toBe('lock');
        expect(glyphs[0]?.getAttribute('aria-hidden')).toBe('true');
      }

      unmount();
    }
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = AccessChip as unknown as ComponentType<Record<string, unknown>>;
    const loose: Record<string, unknown> = { mode: 'read-write', 'data-testid': 'probe', className: 'restyled', style: { color: 'red' }, id: 'x', title: 'hint', role: 'button', tabIndex: 5, tone: 'error' };
    render(<Loose {...loose} />);
    const chip = screen.getByTestId('probe');
    expect(chip.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title', 'role', 'tabindex', 'data-ov-tone']) {
      expect(chip.hasAttribute(attribute), attribute).toBe(false);
    }
  });

  it('has closed props: one of the three modes, no text of the caller\'s, no tone, no className, no style', () => {
    // Types only: these are never rendered.
    const accepted: AccessChipProps[] = [{ mode: 'read-only' }, { mode: 'write-only' }, { mode: 'read-write' }];
    // @ts-expect-error a mode outside the closed set
    const unknownMode: AccessChipProps = { mode: 'execute' };
    // @ts-expect-error a chip has a mode
    const modeless: AccessChipProps = {};
    // @ts-expect-error the code is the part's, not the caller's
    const withCode: AccessChipProps = { mode: 'read-only', children: 'R' };
    // @ts-expect-error a tone follows the mode: it is not the caller's
    const withTone: AccessChipProps = { mode: 'read-only', tone: 'error' };
    // @ts-expect-error className is not a prop of a kit part
    const withClass: AccessChipProps = { mode: 'read-only', className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: AccessChipProps = { mode: 'read-only', style: { color: 'red' } };
    expect([accepted, unknownMode, modeless, withCode, withTone, withClass, withStyle]).toHaveLength(7);
  });
});

// The a11y matrix of the examples: what a user of assistive technology meets for each state an AccessChip is shown in.
const MATRIX: Readonly<Record<string, readonly AccessMode[]>> = {
  ReadOnly: ['read-only'],
  ReadWrite: ['read-write'],
  WriteOnly: ['write-only'],
  InColumn: ['read-write', 'read-only', 'write-only'],
};

describe('AccessChip examples: the a11y matrix', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [exampleName, modes] of Object.entries(MATRIX)) {
    const Example = (examples as Record<string, () => ReactElement>)[exampleName];
    it(`${exampleName}: ${modes.join(', ')}`, () => {
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      const chips = [...container.querySelectorAll('[data-ov-part="access-chip"]')];
      expect(chips.map((chip) => chip.getAttribute('data-ov-mode'))).toEqual([...modes]);
      // each chip reads as its words, once; a state is never the colour alone
      for (const [mode, , words] of MODES) {
        expect(screen.queryAllByText(words), words).toHaveLength(modes.filter((candidate) => candidate === mode).length);
      }

      for (const svg of container.querySelectorAll('svg')) {
        expect(svg.getAttribute('aria-hidden')).toBe('true');
      }

      expect(container.querySelector('[title], button, a, [tabindex]')).toBeNull();
    });
  }
});

// The stylesheet, as the rules it holds: jsdom lays nothing out, so what the stylesheet must say is asserted here and what a browser paints from it is probed in WebKit and Chromium.
const css = await readFile(path.join(import.meta.dirname, 'AccessChip.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the AccessChip stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it('is a line of text high with its 1 px edge inside the line, so a cell of a 24 px row holds it: 12/16 type, a 6 px side, the control radius, one line', () => {
    const root = rule('.root');
    expect(root['box-sizing']).toBe('border-box');
    expect(root.height).toBe('var(--ov-lh-16)');
    expect(root.border).toBe('1px solid var(--_border)');
    expect(root.padding).toBe('0 var(--ov-spacing-6)');
    expect(root['border-radius']).toBe('var(--ov-radius-control)');
    expect(root['font-size']).toBe('var(--ov-fs-12)');
    expect(root['line-height']).toBe('var(--ov-lh-16)');
    expect(root['font-weight']).toBe('400');
    expect(root['white-space']).toBe('nowrap');
    expect(root['vertical-align']).toBe('top');
    expect(root.position).toBe('relative');
  });

  it('takes the info tone for a write, and the muted one, as `Chip` has it, for read access alone', () => {
    const root = rule('.root');
    expect(root['--_border']).toBe('var(--ov-info-border)');
    expect(root['--_bg']).toBe('var(--ov-info-bg)');
    expect(root['--_fg']).toBe('var(--ov-link)');
    const quiet = rule('.root[data-ov-mode=\'read-only\']');
    expect(quiet['--_border']).toBe('var(--ov-border-subtle)');
    expect(quiet['--_bg']).toBe('var(--ov-bg-inline)');
    expect(quiet['--_fg']).toBe('var(--ov-fg-muted)');
  });

  it('takes the words out of the flow, 1 px and clipped, for assistive technology alone', () => {
    const words = rule('.words');
    expect(words.position).toBe('absolute');
    expect(words['inline-size']).toBe('1px');
    expect(words['block-size']).toBe('1px');
    expect(words['clip-path']).toBe('inset(50%)');
    expect(words.overflow).toBe('hidden');
  });
});
