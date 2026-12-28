import { VisualSourceProvider } from '@omniviewdev/kit';
import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SessionGlyph, SubjectGlyph } from './SubjectGlyph';
import { fakeVisuals } from './testingVisuals';

// The glyph of what a tab, a card or a row is about: the tool's or the page's glyph, and the resource as the window's visual store has it. The store is the backend's; here it is invented, by key.

const watched = vi.hoisted(() => vi.fn<(key?: string) => void>());
vi.mock('@omniviewdev/runtime/ui/v2', async (importOriginal) => ({
  ...(await importOriginal<typeof Runtime>()),
  useWatchedVisual: watched,
}));

afterEach(() => {
  cleanup();
  watched.mockClear();
});

const RESOURCE = 'res:["omniview.address.v1","acme","north","acme:/items",[],"orders-api"]';
const TYPE = 'type:acme/acme:/items';

/** The glyphs a part draws, in document order: the tile's own first, then its badge's. A picture is not a glyph. */
const glyphsOf = (root: HTMLElement): Array<string | null> =>
  [...root.querySelectorAll('[data-ov-glyph]')].map((glyph) => glyph.getAttribute('data-ov-glyph'));
const picturesOf = (root: HTMLElement): Array<string | null> =>
  [...root.querySelectorAll('img')].map((picture) => picture.getAttribute('src'));

describe('the glyph of a resource', () => {
  it("is its own visual in the store, else its type's, else the glyph of its kind, and never a word of what it is", () => {
    const store = fakeVisuals({ [RESOURCE]: { icon: 'layers' }, [TYPE]: { icon: 'database' } });
    const subject = { visual: RESOURCE, type: TYPE, fallback: 'server' };
    const { container, rerender } = render(
      <VisualSourceProvider source={store.source}>
        <SubjectGlyph icon="box" subject={subject} />
      </VisualSourceProvider>,
    );
    expect(glyphsOf(container)).toEqual(['layers']);

    rerender(
      <VisualSourceProvider source={store.source}>
        <SubjectGlyph icon="box" subject={{ ...subject, visual: 'res:another' }} />
      </VisualSourceProvider>,
    );
    expect(glyphsOf(container)).toEqual(['database']);

    rerender(
      <VisualSourceProvider source={store.source}>
        <SubjectGlyph icon="box" subject={{ fallback: 'server' }} />
      </VisualSourceProvider>,
    );
    expect(glyphsOf(container)).toEqual(['server']);
  });

  it('is the glyph the surface has of its own for a subject that names none or one the kit does not have, and for a window that has no store: it never throws in a strip', () => {
    const { container, rerender } = render(<SubjectGlyph icon="box" subject={undefined} />);
    expect(glyphsOf(container)).toEqual(['box']);

    rerender(
      <SubjectGlyph icon="layers" subject={{ visual: RESOURCE, fallback: 'not-a-glyph' }} />,
    );
    expect(glyphsOf(container)).toEqual(['layers']);
  });

  it("asks the host to keep the resource's own key up to date and nothing else: a type's visual is in the window already", () => {
    render(<SubjectGlyph icon="box" subject={{ visual: RESOURCE, type: TYPE }} />);
    expect(watched.mock.calls).toEqual([[RESOURCE]]);

    watched.mockClear();
    render(<SubjectGlyph icon="box" subject={undefined} />);
    expect(watched.mock.calls).toEqual([[undefined]]);
  });

  it("asks for nothing when the key is not a resource's own: the visuals of types, connections and folders reach the window without being asked for", () => {
    render(<SubjectGlyph icon="box" subject={{ visual: 'conn:acme/north' }} />);
    render(<SubjectGlyph icon="box" subject={{ visual: TYPE }} />);
    render(
      <SessionGlyph icon="square-terminal" subject={{ visual: 'folder:acme/f1', type: TYPE }} />,
    );
    expect(watched.mock.calls).toEqual([[undefined], [undefined], [undefined]]);
  });

  it("follows the store for its own key and its type's: a change of the resource's visual draws this glyph with its picture", () => {
    const store = fakeVisuals();
    const { container } = render(
      <VisualSourceProvider source={store.source}>
        <SubjectGlyph icon="box" subject={{ visual: RESOURCE, type: TYPE }} />
      </VisualSourceProvider>,
    );
    expect(glyphsOf(container)).toEqual(['box']);
    expect(store.listeners(RESOURCE)).toBe(1);
    expect(store.listeners(TYPE)).toBe(1);

    store.set(RESOURCE, { src: '/_visuals/orders.png' });
    expect(picturesOf(container)).toEqual(['/_visuals/orders.png']);
  });
});

describe('the glyph of a session', () => {
  it("is the tool's glyph alone for a session about no resource, and asks the host for nothing", () => {
    const { container } = render(<SessionGlyph icon="square-terminal" subject={undefined} />);
    expect(glyphsOf(container)).toEqual(['square-terminal']);
    expect(container.querySelector('[data-ov-tone]')).toBeNull();
    expect(watched.mock.calls).toEqual([[undefined]]);
  });

  it("is the tool's glyph with the resource its session is about as a badge on it: the store's visual for it, else its type's, else the glyph of its kind", () => {
    const store = fakeVisuals({ [RESOURCE]: { icon: 'layers' } });
    const { container, rerender } = render(
      <VisualSourceProvider source={store.source}>
        <SessionGlyph
          icon="square-terminal"
          subject={{ visual: RESOURCE, type: TYPE, fallback: 'server' }}
        />
      </VisualSourceProvider>,
    );
    // The glyph is the tool's, and the badge is the resource: the tool does not turn into the resource.
    expect(glyphsOf(container)).toEqual(['square-terminal', 'layers']);

    rerender(
      <VisualSourceProvider source={store.source}>
        <SessionGlyph
          icon="square-terminal"
          subject={{ visual: 'res:another', type: TYPE, fallback: 'server' }}
        />
      </VisualSourceProvider>,
    );
    expect(glyphsOf(container)).toEqual(['square-terminal', 'server']);

    store.set(TYPE, { icon: 'database' });
    expect(glyphsOf(container)).toEqual(['square-terminal', 'database']);

    rerender(
      <VisualSourceProvider source={store.source}>
        <SessionGlyph icon="square-terminal" subject={{ fallback: 'not-a-glyph' }} />
      </VisualSourceProvider>,
    );
    expect(glyphsOf(container)).toEqual(['square-terminal', 'box']);
  });

  it("asks the host to keep the resource's own key up to date, and draws its picture on the badge when the store has one", () => {
    const store = fakeVisuals({ [RESOURCE]: { src: '/_visuals/orders.png' } });
    const { container } = render(
      <VisualSourceProvider source={store.source}>
        <SessionGlyph icon="square-terminal" subject={{ visual: RESOURCE, type: TYPE }} />
      </VisualSourceProvider>,
    );
    expect(watched.mock.calls).toEqual([[RESOURCE]]);
    expect(picturesOf(container)).toEqual(['/_visuals/orders.png']);
    expect(glyphsOf(container)).toEqual(['square-terminal']);
  });
});
