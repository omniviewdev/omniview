import { act, render } from '@testing-library/react';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import type { TileVisual } from '../KindTile';
import {
  ResourceGlyph,
  VisualSourceProvider,
  type ResourceGlyphProps,
  type VisualSource,
} from './ResourceGlyph';
import * as examples from './ResourceGlyph.examples';

/** A source whose values a test sets, telling only the listeners of the key it changed, as the host's store does. `reads` counts `get`: a glyph that does not render reads nothing. */
function source(initial: Readonly<Record<string, TileVisual>> = {}) {
  const values = new Map(Object.entries(initial));
  const listeners = new Map<string, Set<() => void>>();
  const reads = vi.fn((key: string) => values.get(key));
  const visuals: VisualSource = {
    get: reads,
    subscribe: (key, listener) => {
      const held = listeners.get(key) ?? new Set();
      listeners.set(key, held.add(listener));
      return () => {
        held.delete(listener);
      };
    },
  };
  return {
    visuals,
    reads,
    set(key: string, value: TileVisual | undefined) {
      if (value === undefined) {
        values.delete(key);
      } else {
        values.set(key, value);
      }

      act(() => {
        for (const listener of listeners.get(key) ?? []) {
          listener();
        }
      });
    },
    listening: () =>
      [...listeners.entries()]
        .filter(([, held]) => held.size > 0)
        .map(([key]) => key)
        .sort(),
  };
}

const glyphs = (container: HTMLElement) =>
  [...container.querySelectorAll('svg')].map((svg) => svg.getAttribute('data-ov-glyph'));

describe('the default the host made for a connection', () => {
  it('is no visual of a glyph: it keeps its own glyph and tone, until somebody chose', () => {
    const store = source({ 'conn:acme/n': { letters: 'NY', tone: 'pink', auto: true } });
    const { container } = render(
      <VisualSourceProvider source={store.visuals}>
        <ResourceGlyph visual="conn:acme/n" fallback="server" tone="red" />
      </VisualSourceProvider>,
    );
    const tone = () => container.querySelector('[data-ov-tone]')?.getAttribute('data-ov-tone');
    expect(container.querySelector('[data-ov-glyph="server"]')).not.toBeNull();
    expect(tone()).toBe('red');
    store.set('conn:acme/n', { letters: 'NY', tone: 'teal' });
    expect(tone()).toBe('teal');
  });
});

describe('ResourceGlyph', () => {
  it("draws its fallback, and its badge's, where no source is provided: no subscription, no error", () => {
    const { container } = render(
      <ResourceGlyph
        visual="res:a"
        type="type:t"
        fallback="square-terminal"
        size={16}
        badge={{ visual: 'res:b', fallback: 'box' }}
      />,
    );
    expect(glyphs(container)).toEqual(['square-terminal', 'box']);
    expect(container.firstElementChild?.getAttribute('aria-hidden')).toBe('true');
    expect(container.firstElementChild?.getAttribute('data-ov-size')).toBe('16');
  });

  it("resolves the object's visual, else its type's, else the fallback, and follows each change", () => {
    const host = source({ 'type:t': { icon: 'layers', tone: 'blue' } });
    const { container } = render(
      <VisualSourceProvider source={host.visuals}>
        <ResourceGlyph visual="res:a" type="type:t" fallback="box" />
      </VisualSourceProvider>,
    );
    const tile = container.firstElementChild!;
    expect(glyphs(container)).toEqual(['layers']);
    expect(tile.getAttribute('data-ov-tone')).toBe('blue');

    host.set('res:a', { icon: 'database', tone: 'teal' });
    expect(glyphs(container)).toEqual(['database']);
    expect(tile.getAttribute('data-ov-tone')).toBe('teal');

    host.set('res:a', undefined);
    host.set('type:t', undefined);
    expect(glyphs(container)).toEqual(['box']);
    expect(tile.getAttribute('data-ov-tone')).toBe('neutral');
  });

  it('subscribes to its own keys alone, renders only for them, and lets go when its keys change or it unmounts', () => {
    const host = source({ 'res:a': { icon: 'database' } });
    const draw = (props: Partial<ResourceGlyphProps>) => (
      <VisualSourceProvider source={host.visuals}>
        <ResourceGlyph visual="res:a" type="type:t" fallback="box" {...props} />
      </VisualSourceProvider>
    );
    const { container, rerender, unmount } = render(draw({}));
    expect(host.listening()).toEqual(['res:a', 'type:t']);

    host.reads.mockClear();
    host.set('res:other', { icon: 'layers' });
    rerender(draw({ badge: undefined }));
    expect(host.reads).not.toHaveBeenCalled();

    host.set('res:a', { icon: 'server' });
    expect(host.reads).toHaveBeenCalled();
    expect(glyphs(container)).toEqual(['server']);

    rerender(draw({ visual: 'res:b', type: undefined }));
    expect(host.listening()).toEqual(['res:b']);

    unmount();
    expect(host.listening()).toEqual([]);
  });

  it('draws the badge from its own keys, and a badge given inline with the same members does not render the glyph again', () => {
    const host = source({ 'type:widgets': { icon: 'layers', tone: 'blue' } });
    const draw = (badge: ResourceGlyphProps['badge']) => (
      <VisualSourceProvider source={host.visuals}>
        <ResourceGlyph fallback="square-terminal" size={16} badge={badge} />
      </VisualSourceProvider>
    );
    const { container, rerender } = render(
      draw({ visual: 'res:widget', type: 'type:widgets', fallback: 'box' }),
    );
    const badge = () => container.firstElementChild?.lastElementChild;
    expect(glyphs(container)).toEqual(['square-terminal', 'layers']);
    expect(badge()?.getAttribute('data-ov-tone')).toBe('blue');

    host.set('res:widget', { src: '/_visuals/grafana.png', mode: 'image' });
    expect(badge()?.querySelector('img')?.getAttribute('src')).toBe('/_visuals/grafana.png');

    host.reads.mockClear();
    rerender(draw({ visual: 'res:widget', type: 'type:widgets', fallback: 'box' }));
    expect(host.reads).not.toHaveBeenCalled();

    rerender(draw({ visual: 'res:gone', fallback: 'box' }));
    expect(glyphs(container)).toEqual(['square-terminal', 'box']);
  });

  it('announces a resolved identity only when the words beside it do not already say it', () => {
    const host = source({ 'res:a': { icon: 'layers', identity: 'Acme State Metrics' } });
    const draw = (label: string | undefined) => (
      <VisualSourceProvider source={host.visuals}>
        <ResourceGlyph visual="res:a" fallback="box" label={label} />
      </VisualSourceProvider>
    );
    const { container, rerender } = render(draw('metrics-7f9 Widget'));
    expect(container.textContent).toBe('Acme State Metrics');
    expect(container.firstElementChild?.hasAttribute('aria-hidden')).toBe(false);

    rerender(draw('acme-state-metrics-7f9'));
    expect(container.textContent).toBe('');
    expect(container.firstElementChild?.getAttribute('aria-hidden')).toBe('true');

    rerender(draw(undefined));
    expect(container.textContent).toBe('Acme State Metrics');
  });

  it('draws the mark of its brand in place of the fallback glyph, and what the store resolves for it before the mark', () => {
    const { container, unmount } = render(
      <ResourceGlyph visual="res:a" fallback="box" brand="postgresql" size={16} />,
    );
    expect(container.querySelector('[data-ov-brand]')?.getAttribute('data-ov-brand')).toBe(
      'postgresql',
    );
    expect(glyphs(container)).toEqual([]);
    unmount();

    const host = source({ 'res:a': { icon: 'database', tone: 'teal' } });
    const resolved = render(
      <VisualSourceProvider source={host.visuals}>
        <ResourceGlyph visual="res:a" fallback="box" brand="postgresql" />
      </VisualSourceProvider>,
    );
    expect(resolved.container.querySelector('[data-ov-brand]')).toBeNull();
    expect(glyphs(resolved.container)).toEqual(['database']);

    host.set('res:a', undefined);
    expect(resolved.container.querySelector('[data-ov-brand]')?.getAttribute('data-ov-brand')).toBe(
      'postgresql',
    );
    resolved.unmount();

    const unknown = render(<ResourceGlyph fallback="box" brand="unlisted-brand" />);
    expect(unknown.container.querySelector('[data-ov-brand]')).toBeNull();
    expect(glyphs(unknown.container)).toEqual(['box']);
  });

  it("keeps what its glyph says as a mark in the corner of the object's own picture, and draws the glyph alone until there is one", () => {
    const host = source({});
    const badge = () => container.querySelector('[class*="badge"]');
    const draw = (props: Partial<Parameters<typeof ResourceGlyph>[0]>) => (
      <VisualSourceProvider source={host.visuals}>
        <ResourceGlyph visual="res:a" fallback="arrow-up" marked {...props} />
      </VisualSourceProvider>
    );
    const { container, rerender } = render(draw({}));
    expect(glyphs(container)).toEqual(['arrow-up']);
    expect(badge()).toBeNull();

    host.set('res:a', { src: '/_visuals/a.png', mode: 'image' });
    expect(container.querySelector('img')?.getAttribute('src')).toBe('/_visuals/a.png');
    expect(glyphs(container)).toEqual(['arrow-up']);
    expect(badge()).not.toBeNull();

    // A colour or an identity alone takes nothing's place, and neither does the default of the type.
    host.set('res:a', { tone: 'teal', identity: 'Acme' });
    expect(badge()).toBeNull();
    host.set('type:t', { icon: 'package' });
    host.set('res:a', { icon: 'package', tone: 'teal' });
    rerender(draw({ type: 'type:t' }));
    expect(glyphs(container)).toEqual(['package']);
    expect(badge()).toBeNull();
    // The default of the type is what the glyph said, so it is the mark.
    host.set('res:a', { src: '/_visuals/a.png', mode: 'image' });
    expect(glyphs(container)).toEqual(['package']);
    expect(badge()).not.toBeNull();

    rerender(draw({ marked: false }));
    expect(badge()).toBeNull();
  });

  it.each([20, 24, 32] as const)(
    'sets what the page does on a plate of its colour at %s px, with the glyph of the page and never that of the type',
    (size) => {
      const host = source({
        'type:t': { icon: 'package' },
        'res:a': { src: '/_visuals/a.png', mode: 'image' },
      });
      const draw = (marked: 'accent' | 'danger') => (
        <VisualSourceProvider source={host.visuals}>
          <ResourceGlyph
            visual="res:a"
            type="type:t"
            fallback="trash"
            marked={marked}
            size={size}
          />
        </VisualSourceProvider>
      );
      const { container, rerender } = render(draw('danger'));
      expect(container.querySelector('[data-ov-plate]')?.getAttribute('data-ov-plate')).toBe(
        'danger',
      );
      expect(glyphs(container)).toEqual(['trash']);
      rerender(draw('accent'));
      expect(container.querySelector('[data-ov-plate]')?.getAttribute('data-ov-plate')).toBe(
        'accent',
      );
    },
  );

  it.each([true, 'accent'] as const)('has no mark (%s) at 16 px', (marked) => {
    const host = source({ 'res:a': { src: '/_visuals/a.png', mode: 'image' } });
    const { container } = render(
      <VisualSourceProvider source={host.visuals}>
        <ResourceGlyph visual="res:a" fallback="trash" marked={marked} size={16} />
      </VisualSourceProvider>,
    );
    expect(container.querySelector('[class*="badge"]')).toBeNull();
    expect(glyphs(container)).toEqual([]);
  });

  it('passes data-* attributes to its tile and nothing else', () => {
    const { container } = render(<ResourceGlyph fallback="box" data-testid="probe" />);
    expect(container.firstElementChild?.getAttribute('data-testid')).toBe('probe');
  });
});

// The a11y matrix of the examples: each example's tiles, the glyph each draws (a badge's after its tile's), and what is announced.
type Row = { readonly glyphs: readonly string[]; readonly announced: string };
const MATRIX: Readonly<Record<string, Row>> = {
  Fallback: { glyphs: ['box'], announced: '' },
  TypeDefault: { glyphs: ['layers'], announced: '' },
  Resolved: { glyphs: ['database'], announced: 'Postgres' },
  Marked: { glyphs: ['arrow-up', 'rocket', 'arrow-up'], announced: '' },
  MarkedWithPlate: {
    glyphs: [20, 24, 32].flatMap(() => ['rocket', 'arrow-up', 'rocket', 'trash']),
    announced: '',
  },
  Badged: {
    glyphs: ['square-terminal', 'rocket', 'square-terminal', 'layers', 'square-terminal', 'box'],
    announced: '',
  },
};

describe('ResourceGlyph examples: the a11y matrix', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [name, row] of Object.entries(MATRIX)) {
    it(`${name}: ${row.glyphs.join(', ')}`, () => {
      const Example = (examples as Record<string, () => ReactElement>)[name];
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      expect(glyphs(container)).toEqual([...row.glyphs]);
      expect(container.textContent).toBe(row.announced);
      expect(container.querySelectorAll('button, a, [tabindex], [role], [title]')).toHaveLength(0);
    });
  }
});
