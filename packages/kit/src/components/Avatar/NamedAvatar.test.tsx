import { act, fireEvent, render, screen } from '@testing-library/react';
import { Profiler } from 'react';
import { describe, expect, it, vi } from 'vitest';
import type { TileVisual } from '../KindTile';
import { VisualSourceProvider, type VisualSource } from '../ResourceGlyph';
import { Avatar, avatarColorOf, type AvatarProps } from '.';

const box = (container: HTMLElement) => container.firstElementChild as HTMLElement;

// The form of `Avatar` that takes no identity: deprecated, and kept as it was for the plugins that draw with it, but for its shape.
describe('Avatar of a name', () => {
  it('is a rounded square unless it is told to be a circle', () => {
    const { container, rerender } = render(<Avatar name="Ada Lovelace" />);
    expect(box(container)).toHaveProperty('dataset.ovShape', 'square');
    rerender(<Avatar name="Ada Lovelace" shape="circle" />);
    expect(box(container)).toHaveProperty('dataset.ovShape', 'circle');
  });

  it('draws the initials of a name: two words give their first letters, one word its first two', () => {
    const initials: ReadonlyArray<readonly [string, string]> = [
      ['Ada Lovelace', 'AL'],
      ['ada.lovelace', 'AL'],
      ['  north-yard  ', 'NY'],
      ['production', 'PR'],
      ['x', 'X'],
      ['', '?'],
    ];
    for (const [name, expected] of initials) {
      const { container, unmount } = render(<Avatar name={name} />);
      expect(box(container).textContent, name).toBe(expected);
      unmount();
    }
  });

  it('is hidden decoration unless it has a label, and then an image that has that name', () => {
    const { container, rerender } = render(<Avatar name="Ada Lovelace" />);
    expect(box(container).getAttribute('aria-hidden')).toBe('true');
    expect(box(container).hasAttribute('role')).toBe(false);
    expect(screen.queryByRole('img')).toBeNull();

    rerender(<Avatar name="Ada Lovelace" label="Ada Lovelace, owner" />);
    expect(screen.getByRole('img', { name: 'Ada Lovelace, owner' })).toBe(box(container));
    expect(box(container).hasAttribute('aria-hidden')).toBe(false);
  });

  it('takes its tint from the name, the same every time, and a solid fill from a colour', () => {
    const { container, rerender } = render(<Avatar name="Connection A" />);
    expect(box(container)).toHaveProperty('dataset.ovFill', 'tint');
    expect(box(container)).toHaveProperty('dataset.ovColor', 'cyan');
    rerender(<Avatar name="Connection C" />);
    expect(box(container)).toHaveProperty('dataset.ovColor', 'blue');
    rerender(<Avatar name="Connection A" />);
    expect(box(container)).toHaveProperty('dataset.ovColor', 'cyan');

    rerender(<Avatar name="Connection A" color="red" />);
    expect(box(container)).toHaveProperty('dataset.ovFill', 'solid');
    expect(box(container)).toHaveProperty('dataset.ovColor', 'red');
  });

  it('holds a glyph or a picture instead of the initials, and a picture is decoration that decodes off the main thread', () => {
    const { container, rerender } = render(<Avatar name="Connection A" icon="server" />);
    expect(box(container).querySelector('svg')).not.toBeNull();
    expect(box(container).textContent).toBe('');

    rerender(
      <Avatar
        name="Connection A"
        image="data:image/gif;base64,R0lGODlhAQABAAAAACw="
        shape="square"
        size={28}
      />,
    );
    const picture = box(container).querySelector('img');
    expect(picture?.getAttribute('src')).toBe('data:image/gif;base64,R0lGODlhAQABAAAAACw=');
    expect(picture?.getAttribute('alt')).toBe('');
    expect(picture?.getAttribute('decoding')).toBe('async');
    expect(box(container).textContent).toBe('');
    expect(box(container)).toHaveProperty('dataset.ovShape', 'square');
    expect(box(container)).toHaveProperty('dataset.ovSize', '28');
  });

  it('has closed props: one face at a time, and no className or style', () => {
    // Types only: these are never rendered.
    // @ts-expect-error a glyph and a picture are two faces of one box
    const both: AvatarProps = { name: 'A', icon: 'box', image: 'data:,' };
    // @ts-expect-error className is not a prop of a kit part
    const withClass: AvatarProps = { name: 'A', className: 'x' };
    // @ts-expect-error a size outside the closed scale
    const odd: AvatarProps = { name: 'A', size: 18 };
    expect([both, withClass, odd]).toHaveLength(3);
  });
});

/** A store the test drives: a visual for each key, the same object until it is set again, and who listens to which key. */
function store(initial: Readonly<Record<string, TileVisual>> = {}) {
  const visuals = new Map(Object.entries(initial));
  const listeners = new Map<string, Set<() => void>>();
  const subscribe = vi.fn((key: string, listener: () => void) => {
    const own = listeners.get(key) ?? new Set<() => void>();
    listeners.set(key, own);
    own.add(listener);
    return () => {
      own.delete(listener);
    };
  });
  const source: VisualSource = { get: (key) => visuals.get(key), subscribe };
  return {
    source,
    subscribe,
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

const KEY = 'conn:acme/prod';
const PICTURE = '/_visuals/0123456789abcdef.png';

describe("Avatar: what the host's visual store draws for its key", () => {
  it('holds what it would without the key when the store says nothing, and when there is no store at all', () => {
    const { container, rerender } = render(<Avatar name="Production" visual={KEY} />);
    expect(box(container).textContent).toBe('PR');

    rerender(
      <VisualSourceProvider source={store().source}>
        <Avatar name="Production" visual={KEY} icon="server" />
      </VisualSourceProvider>,
    );
    expect(box(container).querySelector('svg')).not.toBeNull();
    expect(box(container).textContent).toBe('');
    expect(box(container)).toHaveProperty('dataset.ovFill', 'tint');
  });

  it("draws the store's picture in place of what it holds, a square showing it whole, and the store's tone as its colour", () => {
    const { source } = store({ [KEY]: { src: PICTURE, tone: 'orange' } });
    const { container } = render(
      <VisualSourceProvider source={source}>
        <Avatar name="Production" visual={KEY} icon="server" shape="square" />
      </VisualSourceProvider>,
    );
    const picture = box(container).querySelector('img');
    expect(picture?.getAttribute('src')).toBe(PICTURE);
    expect(picture?.getAttribute('alt')).toBe('');
    expect(picture?.getAttribute('decoding')).toBe('async');
    expect(box(container).querySelector('svg')).toBeNull();
    expect(box(container)).toHaveProperty('dataset.ovFill', 'solid');
    expect(box(container)).toHaveProperty('dataset.ovColor', 'amber');
  });

  it('draws a monochrome glyph as a mask over the glyph colour, and not as a picture', () => {
    const { source } = store({ [KEY]: { src: PICTURE, mode: 'mask' } });
    const { container } = render(
      <VisualSourceProvider source={source}>
        <Avatar name="Production" visual={KEY} />
      </VisualSourceProvider>,
    );
    expect(box(container).querySelector('img')).toBeNull();
    const mask = box(container).firstElementChild as HTMLElement;
    expect(mask.style.getPropertyValue('--_mask')).toBe(`url("${PICTURE}")`);
    expect(box(container).textContent).toBe('');
  });

  it("ignores a picture that is not a path on the window's own origin: nothing remote, no data, nothing that ends the url early", () => {
    for (const src of [
      'https://example.com/a.png',
      '//example.com/a.png',
      'data:image/png;base64,AAAA',
      '/a.png")',
      'a.png',
    ]) {
      const { source } = store({ [KEY]: { src } });
      const { container, unmount } = render(
        <VisualSourceProvider source={source}>
          <Avatar name="Production" visual={KEY} />
        </VisualSourceProvider>,
      );
      expect(box(container).querySelector('img'), src).toBeNull();
      expect(box(container).textContent, src).toBe('PR');
      unmount();
    }
  });

  it("draws the store's glyph when it has no picture, and what it holds when the glyph is not one the kit has", () => {
    const glyph = store({ [KEY]: { icon: 'database' } });
    const first = render(
      <VisualSourceProvider source={glyph.source}>
        <Avatar name="Production" visual={KEY} />
      </VisualSourceProvider>,
    );
    expect(box(first.container).querySelector('svg')).not.toBeNull();
    expect(box(first.container).textContent).toBe('');
    first.unmount();

    const unknown = store({ [KEY]: { icon: 'not-a-glyph' } });
    const second = render(
      <VisualSourceProvider source={unknown.source}>
        <Avatar name="Production" visual={KEY} />
      </VisualSourceProvider>,
    );
    expect(box(second.container).querySelector('svg')).toBeNull();
    expect(box(second.container).textContent).toBe('PR');
  });

  it('goes back to what it holds when the picture does not load', () => {
    const { source } = store({ [KEY]: { src: PICTURE } });
    const { container } = render(
      <VisualSourceProvider source={source}>
        <Avatar name="Production" visual={KEY} />
      </VisualSourceProvider>,
    );
    const picture = box(container).querySelector('img');
    expect(picture).not.toBeNull();
    fireEvent.error(picture!);
    expect(box(container).querySelector('img')).toBeNull();
    expect(box(container).textContent).toBe('PR');
  });

  it("keeps the colour it was given when the store names no tone, and the store's tone wins when it names one", () => {
    const { source, set } = store({ [KEY]: { src: PICTURE } });
    const { container } = render(
      <VisualSourceProvider source={source}>
        <Avatar name="Production" visual={KEY} color="red" />
      </VisualSourceProvider>,
    );
    expect(box(container)).toHaveProperty('dataset.ovColor', 'red');
    set(KEY, { src: PICTURE, tone: 'teal' });
    expect(box(container)).toHaveProperty('dataset.ovColor', 'cyan');
  });

  it('draws what its caller gave it over the default the host made for a connection, and what somebody chose once they did', () => {
    const { source, set } = store({ [KEY]: { letters: 'PR', tone: 'pink', auto: true } });
    const { container } = render(
      <VisualSourceProvider source={source}>
        <Avatar name="Production" visual={KEY} icon="server" color="red" />
      </VisualSourceProvider>,
    );
    expect(box(container).querySelector('[data-ov-glyph="server"]')).not.toBeNull();
    expect(box(container)).toHaveProperty('dataset.ovColor', 'red');
    set(KEY, { letters: 'PR', tone: 'teal' });
    expect(box(container)).toHaveProperty('dataset.ovColor', 'cyan');
  });

  it('follows the store: the change of its own key draws it again, and the change of another key draws nothing', () => {
    const { source, set, subscribe } = store({ [KEY]: { icon: 'database' } });
    const onRender = vi.fn();
    const { container } = render(
      <Profiler id="avatar" onRender={onRender}>
        <VisualSourceProvider source={source}>
          <Avatar name="Production" visual={KEY} />
        </VisualSourceProvider>
      </Profiler>,
    );
    expect(subscribe.mock.calls.map(([key]) => key)).toEqual([KEY]);
    onRender.mockClear();

    set('conn:acme/other', { icon: 'server' });
    expect(onRender).not.toHaveBeenCalled();

    set(KEY, { src: PICTURE });
    expect(onRender).toHaveBeenCalledTimes(1);
    expect(box(container).querySelector('img')?.getAttribute('src')).toBe(PICTURE);
  });

  it('subscribes to nothing without a key: an avatar of a list that never meets the store costs it nothing', () => {
    const { source, subscribe } = store();
    render(
      <VisualSourceProvider source={source}>
        <Avatar name="Production" />
        <Avatar name="Staging" icon="server" />
      </VisualSourceProvider>,
    );
    expect(subscribe).not.toHaveBeenCalled();
  });
});

describe('avatarColorOf', () => {
  // The names a connection can have: a context name, a cloud arn, a name with a middle dot, one in another script, none, and one with spaces around it.
  const NAMES = [
    'local-landing-a',
    'orders-prod',
    'prod · config',
    'prod · .config/file',
    'staging-eu',
    'dev-sandbox',
    'minikube',
    'docker-desktop',
    'ml-cmb-prd',
    'Ünïcode · 日本語',
    '',
    '  padded  ',
    'Connection A',
    'Connection B',
    'Connection C',
    'Connection D',
  ];

  it('is the tint an avatar of that name takes, for every name, so that another surface says the same colour for the same name', () => {
    for (const name of NAMES) {
      const { container, unmount } = render(<Avatar name={name} icon="server" />);
      expect(box(container), name).toHaveProperty('dataset.ovColor', avatarColorOf(name));
      unmount();
    }
  });

  it('is one of the four hues a name can take (never the colour of a state), the same for the same name, and not one colour for every name', () => {
    expect(avatarColorOf('Connection A')).toBe('cyan');
    expect(avatarColorOf('  Connection A ')).toBe('cyan');
    for (const name of NAMES) {
      expect(['blue', 'purple', 'cyan', 'gray'], name).toContain(avatarColorOf(name));
    }

    expect(new Set(NAMES.map(avatarColorOf)).size).toBeGreaterThan(1);
  });
});
