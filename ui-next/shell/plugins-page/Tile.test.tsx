import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type { Tile as PluginTile } from './core/model';
import { Tile } from './Tile';

// The tile of a plugin, on its own: the kit's icon over what the model says (the glyph, the hue, the image, the state), the two sizes, and that it is decoration. What a plugin's tile looks like is the probe's (jsdom has no layout and no
// paint); here is only what the part is given and what it says in the DOM for the stylesheet to read.

afterEach(cleanup);

const ACCENTS = ['orange', 'green', 'blue', 'purple', 'pink', 'red', 'teal'] as const;

const glyph = (patch: Partial<PluginTile> = {}): PluginTile => ({
  icon: 'box',
  accent: undefined,
  image: undefined,
  status: undefined,
  ...patch,
});

const drawn = (
  tile: PluginTile,
  size: 24 | 28 = 24,
  extra: Record<`data-${string}`, string> = {},
): HTMLElement => {
  const { container } = render(<Tile tile={tile} size={size} {...extra} />);
  const found = container.firstElementChild;
  if (!(found instanceof HTMLElement)) {
    throw new Error('the tile drew nothing');
  }

  return found;
};

describe('the hue', () => {
  it.each(ACCENTS)('says the accent %s the plugin names, for the stylesheet to paint', (accent) => {
    expect(drawn(glyph({ accent }))).toHaveAttribute('data-ov-tone', accent);
  });

  it('says neutral for a plugin that names none, which is the neutral tile in the muted text colour', () => {
    expect(drawn(glyph())).toHaveAttribute('data-ov-tone', 'neutral');
  });

  it('changes with the plugin: the accent a tile was drawn with does not stay when the model says another, or none', () => {
    const { container, rerender } = render(<Tile tile={glyph({ accent: 'blue' })} size={24} />);
    expect(container.firstElementChild).toHaveAttribute('data-ov-tone', 'blue');

    rerender(<Tile tile={glyph({ accent: 'red' })} size={24} />);
    expect(container.firstElementChild).toHaveAttribute('data-ov-tone', 'red');

    rerender(<Tile tile={glyph()} size={24} />);
    expect(container.firstElementChild).toHaveAttribute('data-ov-tone', 'neutral');
  });
});

describe('the box', () => {
  it.each([24, 28] as const)('is %i px, tinted, and the glyph in it is 16 px in both', (size) => {
    const tile = drawn(glyph({ icon: 'server', accent: 'blue' }), size);

    expect(tile).toHaveAttribute('data-ov-size', String(size));
    expect(tile).toHaveAttribute('data-ov-tint', 'true');
    expect(tile.querySelectorAll('svg')).toHaveLength(1);
    expect(tile.querySelector('svg')).toHaveAttribute('data-ov-size', '16');
  });

  it('draws the glyph the model names', () => {
    expect(drawn(glyph({ icon: 'server' })).querySelector('svg')).toHaveAttribute(
      'data-ov-glyph',
      'server',
    );
    expect(drawn(glyph({ icon: 'layers' })).querySelector('svg')).toHaveAttribute(
      'data-ov-glyph',
      'layers',
    );
  });
});

describe("the plugin's own icon", () => {
  it('is drawn as it is in the same box, over no tint, and the glyph stands only where there is none', () => {
    const tile = drawn(glyph({ accent: 'teal', image: '/_/plugins/example/icon?v=0123' }), 28);

    expect(tile.querySelector('img')).toHaveAttribute('src', '/_/plugins/example/icon?v=0123');
    expect(tile.querySelector('svg')).toBeNull();
    expect(tile).toHaveAttribute('data-ov-size', '28');
    expect(tile.querySelector('[data-ov-face]')).toHaveAttribute('data-ov-face', 'image');
  });

  it('stays when the plugin has a state, with the state as a badge on it', () => {
    for (const [status, glyphOfBadge] of [
      ['error', 'status-error'],
      ['progress', 'loader-circle'],
      ['attention', 'status-warning'],
    ] as const) {
      const tile = drawn(glyph({ image: '/_/plugins/example/icon?v=0123', status }));

      expect(tile.querySelector('img')).toHaveAttribute('src', '/_/plugins/example/icon?v=0123');
      expect(tile).toHaveAttribute('data-ov-status', status);
      expect(tile.querySelector('[data-ov-role] svg')).toHaveAttribute(
        'data-ov-glyph',
        glyphOfBadge,
      );
      cleanup();
    }
  });

  it('has no badge for a plugin the model says nothing of', () => {
    expect(
      drawn(glyph({ image: '/_/plugins/example/icon?v=0123' })).querySelector('[data-ov-role]'),
    ).toBeNull();
  });
});

describe('decoration', () => {
  it('is hidden from assistive technology with its glyph: the name beside the tile says what the plugin is', () => {
    const tile = drawn(glyph({ accent: 'teal', status: 'error' }));

    expect(tile).toHaveAttribute('aria-hidden', 'true');
    expect(tile.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
    expect(tile.textContent).toBe('');
    expect(tile.querySelector('button, a, [tabindex], [role]')).toBeNull();
  });

  it("passes `data-*` on to its element, as the kit's parts do, and says its own over them", () => {
    const tile = drawn(glyph({ accent: 'blue' }), 28, {
      'data-pl-part': 'row-tile',
      'data-ov-tone': 'not this one',
      'data-ov-size': 'nor this',
    });

    expect(tile).toHaveAttribute('data-pl-part', 'row-tile');
    expect(tile).toHaveAttribute('data-ov-tone', 'blue');
    expect(tile).toHaveAttribute('data-ov-size', '28');
  });
});
