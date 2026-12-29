import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { Picture, type PictureProps } from './Picture';
import * as examples from './Picture.examples';

const PNG = 'data:image/png;base64,AAAA';
const box = (container: HTMLElement) =>
  container.querySelector<HTMLElement>('[data-ov-part="picture"]');

describe('Picture', () => {
  it('has the proportions of the picture before the picture is there', () => {
    const { container } = render(<Picture src={PNG} alt="A page" width={1500} height={940} />);
    expect(box(container)?.style.getPropertyValue('--_width')).toBe('1500');
    expect(box(container)?.style.getPropertyValue('--_height')).toBe('940');
    const image = screen.getByRole('img', { name: 'A page' });
    expect([image.getAttribute('width'), image.getAttribute('height')]).toEqual(['1500', '940']);
  });

  it('keeps the box and says what it would have shown when the picture cannot be loaded, and tries another source', () => {
    const { container, rerender } = render(
      <Picture src="/pictures/a.webp" alt="A page" width={1500} height={940}>
        <span>1</span>
      </Picture>,
    );
    expect(screen.getByText('1')).toBeTruthy();
    fireEvent.error(screen.getByRole('img'));
    expect(screen.queryByText('1')).toBeNull();
    expect(container.querySelector('img')).toBeNull();
    expect(box(container)?.getAttribute('data-ov-missing')).toBe('true');
    expect(screen.getByRole('img', { name: 'A page' }).textContent).toBe('A page');
    expect(box(container)?.style.getPropertyValue('--_width')).toBe('1500');
    rerender(<Picture src="/pictures/b.webp" alt="Another page" width={1500} height={940} />);
    expect(container.querySelector('img')?.getAttribute('src')).toBe('/pictures/b.webp');
  });

  it.each([
    'https://elsewhere.example/a.png',
    '//elsewhere.example/a.png',
    'data:text/html,x',
    'a.png',
    '',
  ])('never loads %j', (src) => {
    const { container } = render(<Picture src={src} alt="A page" width={10} height={10} />);
    expect(container.querySelector('img')).toBeNull();
    expect(screen.getByRole('img', { name: 'A page' })).toBeTruthy();
  });

  it.each([PNG, 'blob:nodedata:1', '/pictures/a.webp'])('loads %j', (src) => {
    const { container } = render(<Picture src={src} alt="A page" width={10} height={10} />);
    expect(container.querySelector('img')?.getAttribute('src')).toBe(src);
  });

  it('is a button beside the picture, never around what stands on it, and out of reach when there is nothing to enlarge', () => {
    let opened = 0;
    const open = () => {
      opened += 1;
    };

    const { rerender } = render(
      <Picture src={PNG} alt="A page" width={10} height={10} onOpen={open}>
        <button type="button">Mark</button>
      </Picture>,
    );
    const [enlarge, mark] = screen.getAllByRole('button');
    expect(enlarge?.getAttribute('aria-label')).toBe('Enlarge: A page');
    expect(enlarge?.contains(mark ?? null)).toBe(false);
    enlarge?.click();
    expect(opened).toBe(1);
    // Whoever had the focus on it, or comes back to it, still has it.
    enlarge?.focus();
    rerender(<Picture src="nowhere" alt="A page" width={10} height={10} onOpen={open} />);
    expect(screen.getAllByRole('button')).toEqual([enlarge]);
    expect(document.activeElement).toBe(enlarge);
    expect([enlarge?.tabIndex, enlarge?.getAttribute('aria-disabled')]).toEqual([-1, 'true']);
    enlarge?.click();
    expect(opened).toBe(1);
  });

  it('draws another picture as another element, and tries one again that failed before', () => {
    const at = (src: string) => <Picture src={src} alt="A page" width={10} height={10} />;
    const { container, rerender } = render(at('/a.png'));
    const first = container.querySelector('img');
    rerender(at('/b.png'));
    expect(container.querySelector('img')).not.toBe(first);
    fireEvent.error(container.querySelector('img') ?? document.body);
    expect(container.querySelector('img')).toBeNull();
    rerender(at('/a.png'));
    rerender(at('/b.png'));
    expect(container.querySelector('img')?.getAttribute('src')).toBe('/b.png');
  });

  it('says nothing for a picture without words, also where it is missing', () => {
    const { container, rerender } = render(
      <Picture src={PNG} alt="" width={10} height={10} onOpen={() => undefined} />,
    );
    expect(screen.getByRole('button').getAttribute('aria-label')).toBe('Enlarge');
    rerender(<Picture src="https://elsewhere" alt="" width={10} height={10} />);
    const missing = container.querySelector('[data-ov-part="missing"]');
    expect(missing?.hasAttribute('role')).toBe(false);
    expect(missing?.hasAttribute('data-ov-tip')).toBe(false);
    rerender(<Picture src="https://elsewhere" alt="A long story" width={10} height={10} />);
    expect(missing?.getAttribute('data-ov-tip')).toBe('A long story');
  });

  it.each(['https://x/data:image/png;base64,a', ' data:image/png', '//x/a.png', 'javascript:0'])(
    'does not load %s',
    (src) => {
      const { container } = render(<Picture src={src} alt="A page" width={10} height={10} />);
      expect(container.querySelector('img')).toBeNull();
    },
  );

  it('passes data attributes through but owns the part name and the styling', () => {
    const Loose = Picture as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        src={PNG}
        alt="A page"
        width={10}
        height={10}
        data-testid="probe"
        data-ov-part="overridden"
        className="restyled"
        style={{ width: 1 }}
      />,
    );
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('data-ov-part')).toBe('picture');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.style.width).toBe('');
  });

  it('is typed closed', () => {
    // @ts-expect-error a picture says what it shows
    const silent: PictureProps = { src: PNG, width: 1, height: 1 };
    // @ts-expect-error the box needs the picture's size
    const unsized: PictureProps = { src: PNG, alt: 'a' };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: PictureProps = { src: PNG, alt: 'a', width: 1, height: 1, style: { width: 1 } };
    expect([silent, unsized, styled]).toHaveLength(3);
  });
});

describe('the Picture examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(container.querySelectorAll('[data-ov-part="picture"]').length, name).toBeGreaterThan(
        0,
      );
      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map((violation) => violation.id),
        name,
      ).toEqual([]);
      unmount();
    }
  });
});

const css = await readFile(path.join(import.meta.dirname, 'Picture.module.css'), 'utf8');

describe('the Picture stylesheet', () => {
  it('writes only into the component layer; the box takes its size from the caller and the file is out of the flow', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
    expect(declarationsOf(css, '.root')['aspect-ratio']).toBe('var(--_width) / var(--_height)');
    expect(declarationsOf(css, ".root[data-ov-crop='wide']")['aspect-ratio']).toBe('16 / 10');
    expect(
      cssRules(css).find((rule) => rule.selector.includes('.image,'))?.declarations,
    ).toMatchObject({ position: 'absolute', inset: '0' });
  });

  it('shows the picture whole, or its top left corner; it cannot be squeezed and its words start at the first', () => {
    expect(declarationsOf(css, '.image')['object-fit']).toBe('contain');
    expect(declarationsOf(css, ".root[data-ov-crop='wide'] > .image")).toMatchObject({
      'object-fit': 'cover',
      'object-position': 'top left',
    });
    expect(declarationsOf(css, '.root').overflow).toBe('clip');
    expect(declarationsOf(css, '.missing')['justify-content']).toBe('safe center');
    expect(declarationsOf(css, '.open:focus-visible').outline).toContain('2px solid');
  });
});
