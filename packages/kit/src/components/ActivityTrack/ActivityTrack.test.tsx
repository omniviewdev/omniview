import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import { describe, expect, it } from 'vitest';
import { ActivityTrack } from './ActivityTrack';
import { Pieces, Shares, Still, Unknown } from './ActivityTrack.examples';

const bar = () => screen.getByRole('progressbar');
const roles = () => [...bar().children].map((part) => part.getAttribute('data-ov-role') ?? 'left');
const shares = () =>
  [...bar().children].map((part) => (part as HTMLElement).style.getPropertyValue('--_share'));

describe('ActivityTrack', () => {
  it('draws a small count piece by piece, the finished first, whatever order the parts come in', () => {
    render(
      <ActivityTrack
        label="Restart"
        total={6}
        parts={[
          { role: 'bad', count: 1, label: 'failed' },
          { role: 'near', count: 2, label: 'running' },
          { role: 'good', count: 2, label: 'done' },
        ]}
      />,
    );
    expect(roles()).toEqual(['good', 'good', 'near', 'near', 'bad', 'left']);
    expect(bar().getAttribute('aria-valuetext')).toBe('2 done, 2 running, 1 failed');
    expect([bar().getAttribute('aria-valuenow'), bar().getAttribute('aria-valuemax')]).toEqual([
      '2',
      '6',
    ]);
  });

  it('draws 17 and more by their share, in one element for each part', () => {
    const { rerender } = render(
      <ActivityTrack
        label="Restart"
        total={16}
        parts={[{ role: 'good', count: 16, label: 'done' }]}
      />,
    );
    expect(bar().children).toHaveLength(16);
    rerender(
      <ActivityTrack
        label="Restart"
        total={17}
        parts={[
          { role: 'good', count: 5, label: 'done' },
          { role: 'old', count: 2, label: 'stopped' },
        ]}
      />,
    );
    expect(roles()).toEqual(['good', 'old', 'left']);
    expect(shares()).toEqual(['5', '2', '10']);
  });

  it('draws a part of a whole by its share', () => {
    render(
      <ActivityTrack
        label="Copy"
        total={1}
        parts={[{ role: 'good', count: 0.25, label: '' }]}
        valueText="1 of 4 files"
      />,
    );
    expect(shares()).toEqual(['0.25', '0.75']);
    expect(bar().getAttribute('aria-valuetext')).toBe('1 of 4 files');
  });

  it.each([undefined, 0])('claims no measure of a total of %s', (total) => {
    render(
      <ActivityTrack
        label="Scan"
        total={total}
        parts={[{ role: 'good', count: 3, label: 'read' }]}
      />,
    );
    expect(bar().hasAttribute('data-ov-unknown')).toBe(true);
    expect(
      ['aria-valuenow', 'aria-valuemin', 'aria-valuemax'].some((name) => bar().hasAttribute(name)),
    ).toBe(false);
    expect(bar().children).toHaveLength(0);
  });

  it('never draws less than nothing left when the parts are more than the total', () => {
    render(
      <ActivityTrack
        label="Restart"
        total={2}
        parts={[{ role: 'good', count: 3, label: 'done' }]}
      />,
    );
    expect(roles()).toEqual(['good', 'good', 'good']);
    expect(bar().getAttribute('aria-valuenow')).toBe('2');
  });

  it('has no accessibility violation in any example', async () => {
    const { container } = render(
      <>
        <Pieces />
        <Shares />
        <Unknown />
        <Still />
      </>,
    );
    expect(
      (await axe.run(container, { rules: { region: { enabled: false } } })).violations,
    ).toEqual([]);
  });
});
