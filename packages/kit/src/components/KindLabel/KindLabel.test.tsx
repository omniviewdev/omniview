import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render } from '@testing-library/react';
import type { ComponentType, ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { KindLabel, type KindLabelProps } from './KindLabel';
import * as examples from './KindLabel.examples';

describe('KindLabel', () => {
  it('is a glyph and the word, on one span with no role, no tab stop and no title', () => {
    const { container } = render(<KindLabel icon="folder">Dir</KindLabel>);
    const label = container.firstElementChild as HTMLElement;
    expect(label.tagName).toBe('SPAN');
    expect(label.textContent).toBe('Dir');
    expect(label).toHaveProperty('dataset.ovPart', 'kind-label');
    for (const attribute of ['role', 'tabindex', 'title', 'style', 'aria-label']) {
      expect(label.hasAttribute(attribute), attribute).toBe(false);
    }

    const glyph = label.querySelector('svg');
    expect(glyph?.getAttribute('data-ov-glyph')).toBe('folder');
    expect(glyph?.getAttribute('data-ov-size')).toBe('12');
    expect(glyph?.getAttribute('aria-hidden')).toBe('true');
  });

  it('says the whole name as the tip, and no tip when it has none or only blanks', () => {
    const { container, rerender } = render(<KindLabel icon="folder" name="Directory">Dir</KindLabel>);
    expect(container.firstElementChild?.getAttribute('data-ov-tip')).toBe('Directory');
    rerender(<KindLabel icon="folder">Dir</KindLabel>);
    expect(container.firstElementChild?.hasAttribute('data-ov-tip')).toBe(false);
    rerender(<KindLabel icon="folder" name="  ">Dir</KindLabel>);
    expect(container.firstElementChild?.hasAttribute('data-ov-tip')).toBe(false);
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = KindLabel as unknown as ComponentType<Record<string, unknown>>;
    const loose: Record<string, unknown> = { children: 'Dir', icon: 'folder', 'data-testid': 'probe', className: 'restyled', style: { color: 'red' }, id: 'x', title: 'hint', role: 'button', tabIndex: 5 };
    const { getByTestId } = render(<Loose {...loose} />);
    const label = getByTestId('probe');
    expect(label.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title', 'role', 'tabindex']) {
      expect(label.hasAttribute(attribute), attribute).toBe(false);
    }
  });

  it('has closed props: a glyph of the registry, a word that is text, no className, no style, no title', () => {
    // Types only: these are never rendered.
    const accepted: KindLabelProps[] = [{ children: 'Dir', icon: 'folder' }, { children: 'Dir', icon: 'folder', name: 'Directory' }, { children: 'Dir', icon: 'folder', name: undefined }];
    // @ts-expect-error a glyph outside the registry
    const unknownGlyph: KindLabelProps = { children: 'Dir', icon: 'directory' };
    // @ts-expect-error a kind has a glyph
    const glyphless: KindLabelProps = { children: 'Dir' };
    // @ts-expect-error the word is text, not an element
    const elementWord: KindLabelProps = { children: <b>Dir</b>, icon: 'folder' };
    // @ts-expect-error className is not a prop of a kit part
    const withClass: KindLabelProps = { children: 'Dir', icon: 'folder', className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: KindLabelProps = { children: 'Dir', icon: 'folder', style: { color: 'red' } };
    // @ts-expect-error a title is not a prop: a tooltip is the shared host's
    const withTitle: KindLabelProps = { children: 'Dir', icon: 'folder', title: 'hint' };
    expect([accepted, unknownGlyph, glyphless, elementWord, withClass, withStyle, withTitle]).toHaveLength(7);
  });
});

// The a11y matrix of the examples: what a reader of the screen and a user of assistive technology meet for each state a KindLabel is shown in.
type Row = {
  /** The text the example reads as. */
  readonly text: string;
  /** How many glyphs it draws, each decorative. */
  readonly glyphs: number;
  /** The tips it carries, in order. */
  readonly tips: readonly string[];
};
const MATRIX: Readonly<Record<string, Row>> = {
  Plain: { text: 'Dir', glyphs: 1, tips: [] },
  WithName: { text: 'Dir', glyphs: 1, tips: ['Directory'] },
  InColumn: { text: 'FileDirPipeSock', glyphs: 4, tips: ['Regular file', 'Directory', 'Pipe', 'Socket'] },
  Narrow: { text: 'Shared memory segment', glyphs: 1, tips: ['Shared memory segment'] },
};

describe('KindLabel examples: the a11y matrix', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [exampleName, row] of Object.entries(MATRIX)) {
    const Example = (examples as Record<string, () => ReactElement>)[exampleName];
    it(`${exampleName}: reads as ${row.text}, with ${String(row.glyphs)} decorative glyph${row.glyphs === 1 ? '' : 's'}`, () => {
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      expect(container.textContent).toBe(row.text);
      const glyphs = container.querySelectorAll('svg');
      expect(glyphs).toHaveLength(row.glyphs);
      for (const glyph of glyphs) {
        expect(glyph.getAttribute('aria-hidden')).toBe('true');
      }

      expect([...container.querySelectorAll('[data-ov-tip]')].map((element) => element.getAttribute('data-ov-tip'))).toEqual(row.tips);
      // a label is text: nothing in it is a control, and no title is set anywhere
      expect(container.querySelector('button, a, input, [tabindex], [title]')).toBeNull();
    });
  }
});

// The stylesheet, as the rules it holds: jsdom lays nothing out, so what the stylesheet must say is asserted here and what a browser paints from it is probed in WebKit and Chromium.
const css = await readFile(path.join(import.meta.dirname, 'KindLabel.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the KindLabel stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it('is a line of 13/16 type with a 4 px gap, in the plain text colour, that never wraps and sits at the top of its line, as a state does', () => {
    const root = rule('.root');
    expect(root.display).toBe('inline-flex');
    expect(root['align-items']).toBe('center');
    expect(root.gap).toBe('var(--ov-spacing-4)');
    expect(root['font-size']).toBe('var(--ov-fs-13)');
    expect(root['line-height']).toBe('var(--ov-lh-16)');
    expect(root['font-weight']).toBe('400');
    expect(root['font-feature-settings']).toBe('var(--ov-font-features)');
    expect(root.color).toBe('var(--ov-fg)');
    expect(root['white-space']).toBe('nowrap');
    expect(root['vertical-align']).toBe('top');
    expect(root['min-width']).toBe('0');
  });

  it('draws the glyph in the icon role, and never shrinks it', () => {
    const glyph = rule('.root > svg');
    expect(glyph.color).toBe('var(--ov-icon)');
    expect(glyph.flex).toBe('none');
  });

  it('gives way with an ellipsis in the word, the one part that shrinks', () => {
    const word = rule('.word');
    expect(word['min-width']).toBe('0');
    expect(word.overflow).toBe('hidden');
    expect(word['text-overflow']).toBe('ellipsis');
  });
});
