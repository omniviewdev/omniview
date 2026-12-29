import { render, screen } from '@testing-library/react';
import type { ComponentType } from 'react';
import { describe, expect, it } from 'vitest';
import { Badge, badgeName } from './Badge';
import * as examples from './Badge.examples';

// A mark with a name and no text: what is drawn is a glyph and a number, and what is said (the accessible name, the description and the tip) is the caller's words. jsdom has no layout: the structure and the words are asserted, and the stylesheet's rules are read from the file.

describe('Badge', () => {
  it('is one image named by its label, with the same words as its tip', () => {
    render(<Badge icon="lock" label="Recorded by name only" />);
    const badge = screen.getByRole('img', { name: 'Recorded by name only' });
    expect(badge.getAttribute('data-ov-tip')).toBe('Recorded by name only');
    expect(badge.textContent).toBe('');
    expect(badge.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('lock');
  });

  it('describes itself by its detail, in the tip as a second line and for a screen reader after the name', () => {
    render(
      <Badge
        icon="shield"
        label="Sensitive"
        detail="Only identity and relationships are recorded."
      />,
    );
    const badge = screen.getByRole('img', { name: 'Sensitive' });
    expect(badge.getAttribute('data-ov-tip')).toBe(
      'Sensitive\nOnly identity and relationships are recorded.',
    );
    const describedBy = badge.getAttribute('aria-describedby') ?? '';
    expect(document.getElementById(describedBy)?.textContent).toBe(
      'Only identity and relationships are recorded.',
    );
    expect(document.getElementById(describedBy)?.hasAttribute('hidden')).toBe(true);
  });

  it('keeps a sentence for assistive technology in its description and out of the tip, which is then the name alone', () => {
    render(
      <Badge
        icon="shield"
        label="Sensitive"
        description="Only identity and relationships are recorded."
      />,
    );
    const badge = screen.getByRole('img', { name: 'Sensitive' });
    expect(badge.getAttribute('data-ov-tip')).toBe('Sensitive');
    const describedBy = badge.getAttribute('aria-describedby') ?? '';
    expect(document.getElementById(describedBy)?.textContent).toBe(
      'Only identity and relationships are recorded.',
    );
    expect(document.getElementById(describedBy)?.hasAttribute('hidden')).toBe(true);
  });

  it('reads the detail and the description both when it is given both, and tips only the detail', () => {
    render(
      <Badge
        icon="shield"
        label="Sensitive"
        detail="Identity only."
        description="No labels or details are kept."
      />,
    );
    const badge = screen.getByRole('img', { name: 'Sensitive' });
    expect(badge.getAttribute('data-ov-tip')).toBe('Sensitive\nIdentity only.');
    expect(document.getElementById(badge.getAttribute('aria-describedby') ?? '')?.textContent).toBe(
      'Identity only. No labels or details are kept.',
    );
  });

  it('draws a count after the glyph, and a plus after a count that is a lower bound, and says both in its name', () => {
    const { rerender } = render(<Badge count={250} atLeast label="Shown" />);
    const badge = screen.getByRole('img', { name: 'Shown: 250 or more' });
    expect(badge.textContent).toBe('250+');
    rerender(<Badge icon="eye-off" count={0} label="Not observed" />);
    expect(screen.getByRole('img', { name: 'Not observed: 0' }).textContent).toBe('0');
  });

  it('names a count the way a screen reader and the tip read it', () => {
    expect(badgeName('Shown', 3, false)).toBe('Shown: 3');
    expect(badgeName('Shown', 3, true)).toBe('Shown: 3 or more');
    expect(badgeName('Live', undefined, false)).toBe('Live');
  });

  it('is a Tab stop by default, so that a keyboard shows its tip, and is not one inside a row that says the same', () => {
    const { rerender } = render(<Badge icon="lock" label="By name only" />);
    expect(screen.getByRole('img', { name: 'By name only' }).getAttribute('tabindex')).toBe('0');
    rerender(<Badge icon="lock" label="By name only" focusable={false} />);
    expect(screen.getByRole('img', { name: 'By name only' }).hasAttribute('tabindex')).toBe(false);
  });

  it('carries a tone, a pulse and a spin as data for its stylesheet, and none when it has none', () => {
    const { rerender } = render(<Badge icon="dot" label="Live" tone="success" pulse />);
    const live = screen.getByRole('img', { name: 'Live' });
    expect(live.getAttribute('data-ov-tone')).toBe('success');
    expect(live.getAttribute('data-ov-pulse')).toBe('true');
    expect(live.hasAttribute('data-ov-spin')).toBe(false);
    rerender(<Badge icon="loader-circle" label="Starting" spin />);
    const starting = screen.getByRole('img', { name: 'Starting' });
    expect(starting.getAttribute('data-ov-spin')).toBe('true');
    expect(starting.hasAttribute('data-ov-tone')).toBe(false);
    expect(starting.hasAttribute('data-ov-pulse')).toBe(false);
  });

  it('names and counts a status without exposing its decorative glyph', () => {
    render(<Badge label="Jobs running" status="running" count={3} />);
    const badge = screen.getByRole('img', { name: 'Jobs running: 3' });
    expect(badge.textContent).toBe('3');
    const glyph = badge.querySelector('svg');
    expect(glyph?.getAttribute('data-ov-glyph')).toBe('play');
    expect(glyph?.getAttribute('aria-hidden')).toBe('true');
  });

  it('preserves the parent glyph when a plugin refines and then releases its ink', () => {
    const { rerender } = render(
      <Badge
        label="Job failed"
        status={{ owner: 'worker', id: 'stalled', refines: 'status-error' }}
      />,
    );
    const badge = screen.getByRole('img', { name: 'Job failed' });
    const glyph = badge.querySelector('svg');
    expect(glyph?.getAttribute('data-ov-glyph')).toBe('status-error');
    expect(badge.style.getPropertyValue('--_status-refinement')).toBe(
      'var(--ov-plugin-worker_stalled)',
    );

    rerender(<Badge label="Job failed" status="error" />);
    expect(badge.querySelector('svg')).toBe(glyph);
    expect(badge.style.getPropertyValue('--_status-refinement')).toBe('');
  });

  it.each([{ icon: 'lock' }, { range: true }])(
    'rejects a second glyph alongside a status: %j',
    (conflict) => {
      const UntypedBadge = Badge as unknown as ComponentType<Record<string, unknown>>;
      expect(() => render(<UntypedBadge label="Failed" status="error" {...conflict} />)).toThrow(
        /one glyph/u,
      );
    },
  );

  it.each([
    ['trace', 'Trace findings', 'activity'],
    ['debug', 'Debug findings', 'bug'],
    ['info', 'Info findings', 'status-info'],
    ['warning', 'Warning findings', 'status-warning'],
    ['error', 'Error findings', 'status-error'],
    ['fatal', 'Fatal findings', 'octagon-x'],
  ] as const)(
    'draws the %s step as the scale draws it, and says its word before what it is of: "%s"',
    (severity, name, glyph) => {
      render(<Badge severity={severity} label="findings" />);
      const badge = screen.getByRole('img', { name });
      expect(badge.getAttribute('data-ov-severity')).toBe(severity);
      expect(badge.getAttribute('data-ov-tip')).toBe(name);
      expect(badge.textContent).toBe('');
      const mark = badge.querySelector('svg');
      expect(mark?.getAttribute('data-ov-glyph')).toBe(glyph);
      expect(mark?.getAttribute('aria-hidden')).toBe('true');
      expect(mark?.getAttribute('data-ov-size')).toBe('12');
    },
  );

  it('draws no two steps with one glyph, and names each by its word and its count, so that its colour is never the only cue', () => {
    const steps = ['trace', 'debug', 'info', 'warning', 'error', 'fatal'] as const;
    const { container } = render(
      <>
        {steps.map((severity, index) => (
          <Badge key={severity} severity={severity} label="entries" count={index + 1} />
        ))}
      </>,
    );
    const badges = [...container.querySelectorAll('[data-ov-part="badge"]')];
    expect(badges.map((badge) => badge.getAttribute('aria-label'))).toEqual([
      'Trace entries: 1',
      'Debug entries: 2',
      'Info entries: 3',
      'Warning entries: 4',
      'Error entries: 5',
      'Fatal entries: 6',
    ]);
    expect(badges.map((badge) => badge.textContent)).toEqual(['1', '2', '3', '4', '5', '6']);
    const glyphs = badges.map((badge) => badge.querySelector('svg')?.getAttribute('data-ov-glyph'));
    expect(new Set(glyphs).size).toBe(steps.length);
  });

  it('keeps a detail for the tip and a lower bound for the count, as every badge does', () => {
    render(
      <Badge severity="warning" label="findings" count={250} atLeast detail="The list was cut." />,
    );
    const badge = screen.getByRole('img', { name: 'Warning findings: 250 or more' });
    expect(badge.getAttribute('data-ov-tip')).toBe(
      'Warning findings: 250 or more\nThe list was cut.',
    );
    expect(badge.textContent).toBe('250+');
  });

  it.each([{ icon: 'lock' }, { status: 'error' }, { range: true }])(
    'refuses a second glyph alongside a severity: %j',
    (conflict) => {
      const UntypedBadge = Badge as unknown as ComponentType<Record<string, unknown>>;
      expect(() =>
        render(<UntypedBadge label="findings" severity="fatal" {...conflict} />),
      ).toThrow(/one glyph/u);
    },
  );

  it('refuses a tone alongside a severity: the step draws its own', () => {
    const UntypedBadge = Badge as unknown as ComponentType<Record<string, unknown>>;
    expect(() => render(<UntypedBadge label="findings" severity="fatal" tone="error" />)).toThrow(
      /one tone/u,
    );
  });

  it('refuses a badge with no name, or with nothing to draw', () => {
    expect(() => render(<Badge icon="lock" label="  " />)).toThrow(/needs a label/u);
    expect(() => render(<Badge label="Nothing" />)).toThrow(/glyph or a count/u);
    expect(() => render(<Badge icon="lock" range label="Two glyphs" />)).toThrow(/one glyph/u);
  });

  it('draws the tilde of a time known only as a range in place of a glyph, hidden from a screen reader that reads the name', () => {
    const { rerender } = render(
      <Badge range label="Between Dec 6 and Dec 7" detail="Found after a gap." />,
    );
    const bare = screen.getByRole('img', { name: 'Between Dec 6 and Dec 7' });
    expect(bare.textContent).toBe('~');
    expect(bare.querySelector('svg')).toBeNull();
    expect(bare.querySelector('[data-ov-part="range"]')?.getAttribute('aria-hidden')).toBe('true');
    expect(bare.getAttribute('data-ov-tip')).toBe('Between Dec 6 and Dec 7\nFound after a gap.');
    rerender(<Badge range count={3} label="Times are ranges" />);
    const counted = screen.getByRole('img', { name: 'Times are ranges: 3' });
    expect(counted.textContent).toBe('~3');
  });

  it('passes data attributes through to the image', () => {
    render(<Badge icon="lock" label="By name only" data-testid="badge" />);
    expect(screen.getByTestId('badge').getAttribute('data-ov-part')).toBe('badge');
  });
});

describe('the examples', () => {
  it.each(Object.entries(examples))('draws %s', (_name, Example) => {
    const { container, unmount } = render(<Example />);
    expect(container.querySelectorAll('[data-ov-part="badge"]').length).toBeGreaterThan(0);
    for (const badge of container.querySelectorAll('[data-ov-part="badge"]')) {
      expect(badge.getAttribute('aria-label') ?? '').not.toBe('');
    }

    unmount();
  });
});
