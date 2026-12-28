import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { FieldPath } from './FieldPath';

describe('FieldPath', () => {
  it('reads every path whole and says how many more there are', () => {
    const { container } = render(<FieldPath path="a.b[c]" more={['a.d']} />);
    expect(container.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip')).toBe(
      'a.b[c]\na.d',
    );
    const spoken = [...container.querySelectorAll('[data-ov-full] > :not([aria-hidden])')];
    expect(spoken.map((node) => node.textContent)).toEqual(['a.b[c]\na.d']);
    expect(container.textContent).toContain('+1');
    expect(container.textContent).toContain('1 more');
  });
});

describe('FieldPath on a selected row', () => {
  it('draws its quiet words and keys in the text colour of the row', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'FieldPath.module.css'), 'utf8');
    for (const attribute of ["[aria-selected='true']", '[data-ov-selected]']) {
      for (const part of ['.quiet', '.key']) {
        expect(declarationsOf(css, `:global(${attribute}) ${part}`).color).toBe('inherit');
      }
    }
  });
});

describe('FieldPath with wide characters', () => {
  it('gives more way until what is painted fits', () => {
    // Each wide character takes two columns of the code face; the box holds 24 columns.
    const columns = (text: string) =>
      Array.from(text).reduce((sum, character) => sum + (character > '\u2E80' ? 2 : 1), 0);
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(24);
    vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) {
      return columns(this.textContent ?? '');
    });
    const { container } = render(<FieldPath path={`data[${'漢'.repeat(19)}].x`} />);
    const painted = container.querySelector('[data-ov-full] > [aria-hidden]')!;
    expect(columns(painted.textContent ?? '')).toBeLessThanOrEqual(24);
    expect(painted.textContent).toMatch(/x$/);
    vi.restoreAllMocks();
  });
});
