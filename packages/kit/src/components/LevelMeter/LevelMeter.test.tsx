import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { LevelMeter, type LevelMeterProps } from './LevelMeter';
import * as examples from './LevelMeter.examples';

const meter = (name = 'Hardening') => screen.getByRole('meter', { name });
const pips = (root: HTMLElement) => [...root.querySelectorAll<HTMLElement>('[data-ov-part="pip"]')];
const filled = (root: HTMLElement) => pips(root).map((pip) => pip.getAttribute('data-ov-filled') === 'true');

describe('LevelMeter reading', () => {
  it('is a meter named by its label, on the scale from zero to max, with its level in words and in numbers', () => {
    render(<LevelMeter label="Hardening" level={2} max={3} caption="Baseline" />);
    const root = meter();
    expect(root.getAttribute('aria-valuemin')).toBe('0');
    expect(root.getAttribute('aria-valuemax')).toBe('3');
    expect(root.getAttribute('aria-valuenow')).toBe('2');
    expect(root.getAttribute('aria-valuetext')).toBe('Baseline, 2 of 3');
  });

  it('draws the caption beside the pips, in words, so that the level is never a colour alone', () => {
    render(<LevelMeter label="Hardening" level={1} max={3} caption="Privileged" tone="error" />);
    const root = meter();
    expect(root.querySelector('[data-ov-part="caption"]')?.textContent).toBe('Privileged');
    expect(root.textContent).toBe('Privileged');
  });

  it('is not a progress bar: it measures a level, not work that is under way', () => {
    render(<LevelMeter label="Hardening" level={1} max={3} caption="Privileged" />);
    expect(screen.queryByRole('progressbar')).toBeNull();
  });
});

describe('LevelMeter pips', () => {
  it('draws one pip for each step of the scale and fills the first ones, up to the level', () => {
    render(<LevelMeter label="Hardening" level={2} max={4} caption="Fair" />);
    expect(filled(meter())).toEqual([true, true, false, false]);
  });

  it('draws an empty scale for level zero and a full one for the top level', () => {
    const { rerender } = render(<LevelMeter label="Hardening" level={0} max={3} caption="None" />);
    expect(filled(meter())).toEqual([false, false, false]);
    rerender(<LevelMeter label="Hardening" level={3} max={3} caption="All" />);
    expect(filled(meter())).toEqual([true, true, true]);
  });

  it('keeps the level on the scale: it rounds to a whole pip, stops at both ends, and a value that is no number is none', () => {
    const cases: ReadonlyArray<readonly [number, number]> = [
      [2.4, 2],
      [2.6, 3],
      [-3, 0],
      [99, 4],
      [Number.NaN, 0],
    ];
    for (const [level, drawn] of cases) {
      const { unmount } = render(<LevelMeter label="Hardening" level={level} max={4} caption="x" />);
      const root = meter();
      expect(filled(root).filter(Boolean), String(level)).toHaveLength(drawn);
      expect(root.getAttribute('aria-valuenow'), String(level)).toBe(String(drawn));
      unmount();
    }
  });

  it('keeps the scale short and whole: at least one pip, at most ten, a fraction cut off', () => {
    const cases: ReadonlyArray<readonly [number, number]> = [
      [0, 1],
      [-4, 1],
      [2.7, 2],
      [10, 10],
      [50, 10],
      [Number.NaN, 1],
    ];
    for (const [max, drawn] of cases) {
      const { unmount } = render(<LevelMeter label="Hardening" level={1} max={max} caption="x" />);
      const root = meter();
      expect(pips(root), String(max)).toHaveLength(drawn);
      expect(root.getAttribute('aria-valuemax'), String(max)).toBe(String(drawn));
      unmount();
    }
  });

  it('paints the filled pips in the tone it is given and leaves them to the accent without one', () => {
    const { rerender } = render(<LevelMeter label="Hardening" level={1} max={3} caption="x" />);
    expect(meter().getAttribute('data-ov-tone')).toBeNull();
    for (const tone of ['success', 'warning', 'error', 'info', 'muted', 'neutral'] as const) {
      rerender(<LevelMeter label="Hardening" level={1} max={3} caption="x" tone={tone} />);
      expect(meter().getAttribute('data-ov-tone')).toBe(tone);
    }
  });
});

describe('LevelMeter props', () => {
  it('passes data attributes through but owns the role, the name, the children and the styling', () => {
    const Loose = LevelMeter as unknown as (props: Record<string, unknown>) => ReactElement;
    render(<Loose label="Hardening" level={1} max={3} caption="x" data-testid="probe" data-ov-part="overridden" role="img" aria-label="Other" className="restyled" style={{ width: 1 }} tabIndex={0}>extra</Loose>);
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('role')).toBe('meter');
    expect(root.getAttribute('aria-label')).toBe('Hardening');
    expect(root.getAttribute('data-ov-part')).toBe('level-meter');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
    expect(root.hasAttribute('tabindex')).toBe(false);
    expect(root.textContent).toBe('x');
  });

  it('is typed closed', () => {
    // @ts-expect-error the meter needs its accessible name
    const noLabel: LevelMeterProps = { level: 1, max: 3, caption: 'a' };
    // @ts-expect-error the level is said in words, so the caption is required
    const noCaption: LevelMeterProps = { label: 'a', level: 1, max: 3 };
    // @ts-expect-error the tone comes from a closed set
    const tone: LevelMeterProps = { label: 'a', level: 1, max: 3, caption: 'a', tone: 'purple' };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: LevelMeterProps = { label: 'a', level: 1, max: 3, caption: 'a', className: 'x' };
    expect([noLabel, noCaption, tone, styled]).toHaveLength(4);
  });
});

describe('the LevelMeter examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('meter').length, name).toBeGreaterThan(0);
      const result = await axe.run(container, { rules: { 'color-contrast': { enabled: false }, region: { enabled: false } } });
      expect(result.violations.map((violation) => `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`), name).toEqual([]);
      unmount();
    }
  });
});

const css = await readFile(path.join(import.meta.dirname, 'LevelMeter.module.css'), 'utf8');

describe('the LevelMeter stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('draws 8 px square pips on the progress track, and the filled ones in the accent or the tone', () => {
    expect(declarationsOf(css, '.pip')).toMatchObject({ 'inline-size': '8px', 'block-size': '8px', 'background-color': 'var(--ov-progress-track)' });
    expect(declarationsOf(css, '.pip[data-ov-filled=\'true\']')['background-color']).toBe('var(--_fill)');
    expect(declarationsOf(css, '.root')['--_fill']).toBe('var(--ov-accent)');
    expect(declarationsOf(css, '.root[data-ov-tone=\'error\']')['--_fill']).toBe('var(--ov-error-fg)');
    expect(declarationsOf(css, '.root[data-ov-tone=\'success\']')['--_fill']).toBe('var(--ov-success-fg)');
    expect(declarationsOf(css, '.root[data-ov-tone=\'warning\']')['--_fill']).toBe('var(--ov-warning-fg)');
  });
});
