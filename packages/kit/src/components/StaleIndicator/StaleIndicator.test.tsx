import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, cleanup, render, screen } from '@testing-library/react';
import type { ComponentType } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { STATUS_GLYPHS } from '../Status/roles';
import { STALE_GRACE_MS, StaleIndicator, type StaleIndicatorProps } from './StaleIndicator';
import * as examples from './StaleIndicator.examples';

const LABEL = 'Items may be out of date. Showing the last results received. Refresh to update.';
const advance = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('StaleIndicator', () => {
  it('draws nothing until it has stayed mounted for the grace, and then the glyph alone', () => {
    const { container } = render(<StaleIndicator label={LABEL} />);
    expect(container.firstChild).toBeNull();
    advance(STALE_GRACE_MS - 1);
    expect(container.firstChild).toBeNull();
    advance(1);
    const mark = screen.getByRole('img', { name: LABEL });
    expect(container.firstElementChild).toBe(mark);
    expect(container.querySelectorAll('svg')).toHaveLength(1);
    // the glyph of the attention role (design 13 SR1: stale is attention), whichever glyph the role has
    expect(container.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe(
      STATUS_GLYPHS.attention,
    );
  });

  it('is ten seconds by default: longer than a page change or a Refresh takes, shorter than the 30 s a page waits for one', () => {
    expect(STALE_GRACE_MS).toBe(10_000);
  });

  it('is never drawn by a change that is current again within the grace, because it goes with its element', () => {
    const { container, unmount } = render(<StaleIndicator label={LABEL} />);
    advance(STALE_GRACE_MS - 1);
    unmount();
    advance(STALE_GRACE_MS * 3);
    expect(container.firstChild).toBeNull();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('counts its grace from the moment it mounts, and a new one starts a new count', () => {
    const { rerender, container } = render(<StaleIndicator label={LABEL} />);
    advance(STALE_GRACE_MS - 1000);
    rerender(<StaleIndicator label="Items are still out of date. Refresh to update." />);
    expect(container.firstChild).toBeNull();
    advance(1000);
    expect(
      screen.getByRole('img', { name: 'Items are still out of date. Refresh to update.' }),
    ).toBeTruthy();
    cleanup();
    const next = render(<StaleIndicator label={LABEL} />);
    advance(STALE_GRACE_MS - 1);
    expect(next.container.firstChild).toBeNull();
  });

  it('draws at once with a grace of 0, and sets no timer', () => {
    render(<StaleIndicator label={LABEL} graceMs={0} />);
    expect(screen.getByRole('img', { name: LABEL })).toBeTruthy();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('takes the grace the caller gives it', () => {
    const { container } = render(<StaleIndicator label={LABEL} graceMs={2500} />);
    advance(2499);
    expect(container.firstChild).toBeNull();
    advance(1);
    expect(screen.getByRole('img', { name: LABEL })).toBeTruthy();
  });

  it('is named and explained by its one label: an image, the tip of the shared host, and a Tab stop so that a keyboard can show it', () => {
    render(<StaleIndicator label={LABEL} graceMs={0} />);
    const mark = screen.getByRole('img', { name: LABEL });
    expect(mark.tagName).toBe('SPAN');
    expect(mark.getAttribute('data-ov-tip')).toBe(LABEL);
    expect(mark.getAttribute('tabindex')).toBe('0');
    for (const attribute of ['title', 'style', 'aria-describedby']) {
      expect(mark.hasAttribute(attribute), attribute).toBe(false);
    }

    // the label is the name and the tip; nothing is drawn as text
    expect(mark.textContent).toBe('');
  });

  it('keeps a sentence for assistive technology in its description, and the tip stays the name: a tip is a name', () => {
    render(
      <StaleIndicator
        label="Not live"
        description="Changes are not arriving, so what is shown may be out of date."
        graceMs={0}
      />,
    );
    const mark = screen.getByRole('img', { name: 'Not live' });
    expect(mark.getAttribute('data-ov-tip')).toBe('Not live');
    const described = document.getElementById(mark.getAttribute('aria-describedby') ?? '');
    expect(described?.textContent).toBe(
      'Changes are not arriving, so what is shown may be out of date.',
    );
    expect(described?.hasAttribute('hidden')).toBe(true);
  });

  it('is one element with one glyph, and not a command', () => {
    const { container } = render(<StaleIndicator label={LABEL} graceMs={0} />);
    const mark = screen.getByRole('img', { name: LABEL });
    expect(container.children).toHaveLength(1);
    expect([...mark.children].map((child) => child.tagName.toLowerCase())).toEqual(['svg']);
    expect(container.querySelectorAll('button, a')).toHaveLength(0);
  });

  describe('when it goes', () => {
    const lane = (
      shown: boolean,
      around: { readonly before?: boolean; readonly after?: boolean } = { after: true },
    ) => (
      <div>
        {around.before === true ? <button type="button">Before</button> : null}
        {shown ? <StaleIndicator label={LABEL} graceMs={0} /> : null}
        {around.after === true ? <button type="button">After</button> : null}
      </div>
    );

    it('hands the focus it holds to the control after it, so that the focus is never left on the document', () => {
      const { rerender } = render(lane(true));
      screen.getByRole('img', { name: LABEL }).focus();
      expect(document.activeElement).toBe(screen.getByRole('img', { name: LABEL }));
      rerender(lane(false));
      expect(screen.queryByRole('img', { name: LABEL })).toBeNull();
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'After' }));
    });

    it('hands it to the control before it when none follows, and to a control that Tab stops on: one that is unavailable for a reason is still a stop', () => {
      const { rerender } = render(lane(true, { before: true }));
      screen.getByRole('img', { name: LABEL }).focus();
      rerender(lane(false, { before: true }));
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Before' }));

      cleanup();
      const stops = (shown: boolean) => (
        <div>
          {shown ? <StaleIndicator label={LABEL} graceMs={0} /> : null}
          <button type="button" disabled>
            Native disabled
          </button>
          <button type="button" aria-disabled="true">
            Unavailable
          </button>
        </div>
      );
      const unavailable = render(stops(true));
      screen.getByRole('img', { name: LABEL }).focus();
      unavailable.rerender(stops(false));
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Unavailable' }));
    });

    it('takes the focus from no one: a focus that is elsewhere stays where it is', () => {
      const { rerender } = render(lane(true));
      const after = screen.getByRole('button', { name: 'After' });
      after.focus();
      rerender(lane(false));
      expect(document.activeElement).toBe(after);
    });

    it('leaves the focus on the document when there is nothing beside it to take it', () => {
      const { rerender } = render(lane(true, {}));
      screen.getByRole('img', { name: LABEL }).focus();
      rerender(lane(false, {}));
      expect(document.activeElement).toBe(document.body);
    });
  });

  it('refuses a label that is blank: a glyph with no name tells no one anything', () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    for (const label of ['', '   ']) {
      expect(() => render(<StaleIndicator label={label} />)).toThrow(TypeError);
    }
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = StaleIndicator as unknown as ComponentType<Record<string, unknown>>;
    render(
      <Loose
        label={LABEL}
        graceMs={0}
        data-testid="probe"
        className="restyled"
        style={{ color: 'red' }}
        id="x"
        title="hint"
        role="button"
        onClick={() => undefined}
      />,
    );
    const mark = screen.getByTestId('probe');
    expect(mark.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title']) {
      expect(mark.hasAttribute(attribute), attribute).toBe(false);
    }

    expect(mark.getAttribute('role')).toBe('img');
  });

  it('has closed props: a label that is text and a grace that is a number, no className, no style', () => {
    // Types only: these are never rendered.
    const accepted: StaleIndicatorProps[] = [
      { label: LABEL },
      { label: LABEL, graceMs: 0 },
      { label: LABEL, graceMs: undefined },
      { label: LABEL, description: 'More.' },
      { label: LABEL, 'data-testid': 'probe' },
    ];
    // @ts-expect-error a label is required: the glyph has no other name
    const withoutLabel: StaleIndicatorProps = {};
    // @ts-expect-error className is not a prop of a kit part
    const withClass: StaleIndicatorProps = { label: LABEL, className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: StaleIndicatorProps = { label: LABEL, style: { color: 'red' } };
    // @ts-expect-error the label is text
    const elementLabel: StaleIndicatorProps = { label: <b>stale</b> };
    // @ts-expect-error the grace is a number of milliseconds
    const textGrace: StaleIndicatorProps = { label: LABEL, graceMs: '10s' };
    // @ts-expect-error it is not a command
    const withClick: StaleIndicatorProps = { label: LABEL, onClick: () => undefined };
    expect([
      accepted,
      withoutLabel,
      withClass,
      withStyle,
      elementLabel,
      textGrace,
      withClick,
    ]).toHaveLength(7);
  });

  it('writes nothing to the document root: no attribute, no style, no custom property', () => {
    const root = document.documentElement;
    const before = root.getAttribute('style');
    const records: MutationRecord[] = [];
    const observer = new MutationObserver((list) => records.push(...list));
    observer.observe(root, { attributes: true });
    render(<StaleIndicator label={LABEL} graceMs={0} />);
    observer.disconnect();
    expect(records).toEqual([]);
    expect(root.getAttribute('style')).toBe(before);
    expect([...root.style].filter((property) => property.startsWith('--'))).toEqual([]);
  });
});

// The stylesheet, as the rules it holds (jsdom lays nothing out; a browser's layout is probed in packages/kit/probes).
const css = await readFile(path.join(import.meta.dirname, 'StaleIndicator.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the StaleIndicator stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it('is a box of the control height with the glyph centred, so that it sits in a lane beside the icon commands, and it never shrinks', () => {
    expect(rule('.root')).toMatchObject({
      display: 'inline-grid',
      'place-items': 'center',
      'inline-size': 'var(--ov-control-height)',
      'block-size': 'var(--ov-control-height)',
      'flex-shrink': '0',
    });
  });

  it("has the radius of a control, so that its focus ring is the shape of the icon commands' beside it", () => {
    expect(rule('.root')).toMatchObject({ 'border-radius': 'var(--ov-radius-control)' });
  });

  it('is no command: no fill, no border, no hover, and the ordinary pointer', () => {
    const declared = Object.keys(rule('.root'));
    for (const property of ['background', 'background-color', 'border', 'color']) {
      expect(declared, property).not.toContain(property);
    }

    expect(rule('.root')).toMatchObject({ cursor: 'default' });
    expect(cssRules(css).filter((entry) => entry.selector.includes(':hover'))).toEqual([]);
  });

  it('shows the keyboard focus the way every control does', () => {
    expect(rule('.root:focus-visible')).toMatchObject({
      outline: '2px solid var(--ov-focus-ring)',
      'outline-offset': '2px',
    });
  });

  it('uses only tokens for colour and size, and no hex colour', () => {
    expect(css).not.toMatch(/#[0-9a-f]{3,8}\b/i);
  });
});

describe('the examples of StaleIndicator', () => {
  const entries = Object.entries(examples) as Array<[string, ComponentType]>;

  it('has the one example: the mark by itself', () => {
    expect(entries.map(([name]) => name)).toEqual(['Default']);
  });

  for (const [name, Example] of entries) {
    it(`renders ${name} as the glyph, named, with no title attribute or inline style`, () => {
      const { container } = render(<Example />);
      expect(screen.getByRole('img', { name: /may be out of date/ })).toBeTruthy();
      expect(container.querySelector('[title], [style]')).toBeNull();
    });
  }
});
