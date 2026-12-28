import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import type { ComponentType } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DATA_COLORS } from '../../theme/dataColor';
import { Sparkline, type SparklineProps } from './Sparkline';
import * as examples from './Sparkline.examples';

describe('Sparkline', () => {
  it('is an image named by its label, with the line and a dot on the newest sample, and no tab stop', () => {
    render(<Sparkline label="Host CPU, 12%" values={[0, 50, 100]} max={100} />);

    const image = screen.getByRole('img', { name: 'Host CPU, 12%' });
    expect(image.tagName.toLowerCase()).toBe('svg');
    expect(image.querySelector('[data-ov-part="line"]')?.getAttribute('d')).toBe('M2 14L24 8L46 2');
    const point = image.querySelector('[data-ov-part="point"]');
    expect(point?.getAttribute('cx')).toBe('46');
    expect(point?.getAttribute('cy')).toBe('2');
    expect(image.hasAttribute('tabindex')).toBe(false);
    expect(image.getAttribute('viewBox')).toBe('0 0 48 16');
  });

  it('draws only its baseline when there is no sample, so that a row keeps its shape while it waits', () => {
    render(<Sparkline label="No samples" values={[]} />);

    const image = screen.getByRole('img', { name: 'No samples' });
    expect(image.querySelector('[data-ov-part="baseline"]')).not.toBeNull();
    expect(image.querySelector('[data-ov-part="line"]')).toBeNull();
    expect(image.querySelector('[data-ov-part="point"]')).toBeNull();
  });

  it('draws the dot of a lone sample and no line segment', () => {
    render(<Sparkline label="One sample" values={[30]} max={50} />);

    const image = screen.getByRole('img', { name: 'One sample' });
    expect(image.querySelector('[data-ov-part="line"]')?.getAttribute('d')).toBe('M46 6.8h0');
    expect(image.querySelector('[data-ov-part="point"]')?.getAttribute('cx')).toBe('46');
  });

  it('takes its tone and its width from closed scales, and is neutral and 48 wide without them', () => {
    const { rerender } = render(<Sparkline label="Line" values={[1, 2]} />);
    const image = screen.getByRole('img', { name: 'Line' });
    expect(image).toHaveProperty('dataset.ovTone', 'neutral');
    expect(image).toHaveProperty('dataset.ovWidth', '48');

    rerender(<Sparkline label="Line" values={[1, 2]} tone="error" width={96} />);
    expect(image).toHaveProperty('dataset.ovTone', 'error');
    expect(image).toHaveProperty('dataset.ovWidth', '96');
    expect(image.getAttribute('viewBox')).toBe('0 0 96 16');
  });

  it('makes room for the samples it is given a capacity for, and grows from the right edge', () => {
    render(<Sparkline label="Young line" values={[0, 10]} max={10} capacity={5} />);

    expect(
      screen
        .getByRole('img', { name: 'Young line' })
        .querySelector('[data-ov-part="line"]')
        ?.getAttribute('d'),
    ).toBe('M35 14L46 2');
  });

  it('does not replace its line when the samples are the same, and follows them when they change', () => {
    const { rerender } = render(<Sparkline label="Line" values={[1, 2, 3]} />);
    const before = screen.getByRole('img', { name: 'Line' }).querySelector('[data-ov-part="line"]');
    rerender(<Sparkline label="Line" values={[1, 2, 3]} />);
    expect(screen.getByRole('img', { name: 'Line' }).querySelector('[data-ov-part="line"]')).toBe(
      before,
    );

    rerender(<Sparkline label="Line" values={[3, 2, 1]} />);
    expect(
      screen
        .getByRole('img', { name: 'Line' })
        .querySelector('[data-ov-part="line"]')
        ?.getAttribute('d'),
    ).toBe('M2 2L24 6L46 10');
  });

  it('keeps its props closed: data attributes reach the image and nothing else does', () => {
    const loose: Record<string, unknown> = {
      label: 'Line',
      values: [1],
      className: 'restyled',
      style: { color: 'red' },
      id: 'x',
      title: 'hint',
      tabIndex: 3,
      'data-testid': 'probe',
    };
    render(<Sparkline {...(loose as SparklineProps)} />);

    const image = screen.getByTestId('probe');
    expect(image.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title', 'tabindex']) {
      expect(image.hasAttribute(attribute), attribute).toBe(false);
    }

    // @ts-expect-error className is not a prop of a kit part
    const withClass: SparklineProps = { label: 'Line', values: [], className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: SparklineProps = { label: 'Line', values: [], style: { color: 'red' } };
    expect([withClass, withStyle]).toHaveLength(2);
  });

  it('keeps the empty baseline visible and applies category hues only to explicitly toned samples', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'Sparkline.module.css'), 'utf8');
    expect(declarationsOf(css, '.base').stroke).toBe('var(--ov-border-control)');
    expect(declarationsOf(css, '.root')['--_color']).toBe('var(--ov-icon)');
    for (const hue of DATA_COLORS) {
      expect(declarationsOf(css, `.root[data-ov-tone='${hue}']`)['--_color']).toBe(
        `var(--ov-data-${hue})`,
      );
    }
  });

  it('writes only into the component layer and moves nothing', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'Sparkline.module.css'), 'utf8');
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
    expect(css).not.toMatch(/animation|transition|@keyframes/);
  });

  it.each(Object.entries(examples))(
    'draws the %s example as images with names',
    (_name, Example) => {
      const Component = Example as ComponentType;
      const { container, unmount } = render(<Component />);
      const images = container.querySelectorAll('svg[role="img"]');
      expect(images.length).toBeGreaterThan(0);
      for (const image of images) {
        expect(image.getAttribute('aria-label') ?? '').not.toBe('');
      }

      unmount();
    },
  );
});
