import { act, fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { IdentityRef } from '../../shared/identityRef';
import type { TileVisual } from '../KindTile';
import { VisualSourceProvider, type VisualSource } from '../ResourceGlyph';
import { Avatar, type IdentityAvatarProps } from './Avatar';

const PROD: IdentityRef = { visual: 'conn:acme/prod', name: 'orders-prod' };
const PICTURE = `/_visuals/${'a'.repeat(64)}.png`;

/** A store the test drives: a visual for each key, and who listens to which key. */
function store(initial: Readonly<Record<string, TileVisual>> = {}) {
  const visuals = new Map(Object.entries(initial));
  const listeners = new Map<string, Set<() => void>>();
  const source: VisualSource = {
    get: (key) => visuals.get(key),
    subscribe: (key, listener) => {
      const own = listeners.get(key) ?? new Set<() => void>();
      listeners.set(key, own.add(listener));
      return () => own.delete(listener);
    },
  };
  return {
    source,
    listeners,
    set: (key: string, visual: TileVisual) => {
      visuals.set(key, visual);
      act(() => {
        listeners.get(key)?.forEach((listener) => {
          listener();
        });
      });
    },
  };
}

const lettersOf = (root: Element | null) =>
  root?.querySelector('[data-ov-letters]')?.getAttribute('data-ov-letters');

function draw(visual: TileVisual | undefined, props: Partial<IdentityAvatarProps> = {}) {
  const { container } = render(
    <VisualSourceProvider
      source={store(visual === undefined ? {} : { [PROD.visual]: visual }).source}
    >
      <Avatar identity={PROD} {...props} />
    </VisualSourceProvider>,
  );
  return container.firstElementChild as HTMLElement;
}

describe('Avatar', () => {
  it('draws the letters and the colour the store holds for the connection, and nothing of its name', () => {
    const root = draw({ letters: 'OP', tone: 'pink' });
    expect(lettersOf(root)).toBe('OP');
    expect(root.textContent, 'copied text has no letters in it').toBe('');
    expect(root).toHaveProperty('dataset.ovTone', 'pink');
    expect(root.querySelectorAll('*')).toHaveLength(1);
  });

  it('draws one neutral character for a connection the store does not know, and for none', () => {
    expect(lettersOf(draw(undefined))).toBe('O');
    expect(draw(undefined)).toHaveProperty('dataset.ovTone', 'neutral');
    expect(lettersOf(draw(undefined, { identity: { visual: 'conn:acme/x', name: ' ' } }))).toBe(
      '?',
    );
    expect(
      lettersOf(draw(undefined, { identity: { visual: 'conn:acme/x', name: '🇩🇪 prod' } })),
      'a flag is one character',
    ).toBe('🇩🇪');
  });

  it('draws a glyph in place of the letters, and the letters for a glyph the kit does not have', () => {
    const glyph = draw({ letters: 'OP', icon: 'shield' });
    expect(glyph.querySelector('svg')).not.toBeNull();
    expect(lettersOf(glyph)).toBeUndefined();
    expect(lettersOf(draw({ letters: 'OP', icon: 'no-such-glyph' }))).toBe('OP');
  });

  it('draws a stored picture from its three sizes at the size of the box', () => {
    const image = draw({ letters: 'OP', src: PICTURE }, { size: 40 }).querySelector('img');
    const base = PICTURE.slice(0, -4);
    expect(image?.getAttribute('srcset')).toBe(
      `${base}-32.png 32w, ${base}-64.png 64w, ${PICTURE} 128w`,
    );
    expect(image?.getAttribute('sizes')).toBe('40px');
    expect(image?.getAttribute('alt')).toBe('');
  });

  it('draws the letters when the picture does not load', () => {
    const root = draw({ letters: 'OP', src: PICTURE });
    fireEvent.error(root.querySelector('img') as HTMLElement);
    expect(root.querySelector('img')).toBeNull();
    expect(lettersOf(root)).toBe('OP');
  });

  it("draws a person's own glyph as a mask, never as a picture", () => {
    const root = draw({ letters: 'OP', src: PICTURE, mode: 'mask' });
    expect(root.querySelector('img')).toBeNull();
    expect(root.querySelector('[style]')?.getAttribute('style')).toContain(PICTURE);
  });

  it("ignores a picture that is not a path on the window's own origin", () => {
    for (const src of [
      'https://example.com/a.png',
      '//example.com/a.png',
      'data:image/png;base64,AA',
      '/a.png")',
    ]) {
      const root = draw({ letters: 'OP', src });
      expect(root.querySelector('img'), src).toBeNull();
      expect(lettersOf(root), src).toBe('OP');
    }
  });

  it('draws the picture an editor made itself in a preview, and listens to nothing then', () => {
    const { source, listeners } = store({ [PROD.visual]: { letters: 'OP' } });
    const { container } = render(
      <VisualSourceProvider source={source}>
        <Avatar identity={PROD} preview={{ src: 'data:image/png;base64,AA', tone: 'red' }} />
      </VisualSourceProvider>,
    );
    expect(container.querySelector('img')?.getAttribute('src')).toBe('data:image/png;base64,AA');
    expect(container.querySelector('img')?.hasAttribute('srcset')).toBe(false);
    expect(listeners.size).toBe(0);
  });

  it('follows its own key and is not drawn again for another', () => {
    const held = store({ [PROD.visual]: { letters: 'OP', tone: 'pink' } });
    const { container } = render(
      <VisualSourceProvider source={held.source}>
        <Avatar identity={PROD} />
      </VisualSourceProvider>,
    );
    expect([...held.listeners.keys()]).toEqual([PROD.visual]);
    held.set(PROD.visual, { letters: 'P1', tone: 'red' });
    expect(lettersOf(container)).toBe('P1');
    expect(container.firstElementChild).toHaveProperty('dataset.ovTone', 'red');
  });

  it('is hidden decoration unless it has a label, and then an image that has that name', () => {
    expect(draw({ letters: 'OP' }).getAttribute('aria-hidden')).toBe('true');
    draw({ letters: 'OP' }, { label: 'orders-prod' });
    expect(screen.getByRole('img', { name: 'orders-prod' })).toBeTruthy();
  });

  it('marks a connected one, and makes the letters that need more room smaller at 16', () => {
    const root = draw({ letters: 'MW' }, { connected: true, size: 16 });
    expect(root.hasAttribute('data-ov-connected')).toBe(true);
    expect(root.firstElementChild).toHaveProperty('dataset.ovWide', '2');
    expect(draw({ letters: 'OP' }).firstElementChild?.hasAttribute('data-ov-wide')).toBe(false);
  });

  it('has closed props', () => {
    const onClick = vi.fn();
    // @ts-expect-error a shape is not a prop: the tile is always a rounded square
    const shape: IdentityAvatarProps = { identity: PROD, shape: 'circle' };
    // @ts-expect-error a size outside the closed scale
    const odd: IdentityAvatarProps = { identity: PROD, size: 18 };
    // @ts-expect-error nor is a handler
    const press: IdentityAvatarProps = { identity: PROD, onClick };
    expect([shape, odd, press]).toHaveLength(3);
  });
});

describe('an avatar of a person', () => {
  it('is the initials of the name in a circle, whatever the store holds', () => {
    const { container } = render(<Avatar person="Ada Lovelace" size={16} label="Ada" />);
    const circle = container.firstElementChild;
    expect(circle?.getAttribute('data-ov-shape')).toBe('circle');
    expect(circle?.getAttribute('data-ov-size')).toBe('16');
    expect(circle?.textContent).toBe('AL');
    expect(screen.getByRole('img', { name: 'Ada' })).toBe(circle);
  });
});

it('previews a glyph that is not stored yet, and draws none that the store would name so', () => {
  const src = 'data:image/png;base64,iVBORw0KGgo=';
  const mask = (root: Element) => root.querySelector('[style*="--_mask"]');
  expect(mask(draw(undefined, { preview: { letters: 'A', src, mode: 'mask' } }))).not.toBeNull();
  expect(mask(draw({ letters: 'A', src, mode: 'mask' }))).toBeNull();
});
