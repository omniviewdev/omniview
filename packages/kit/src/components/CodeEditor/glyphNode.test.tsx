import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Icon, type IconName } from '../Icon';
import { GLYPHS } from '../Icon/glyphs';
import type { TileVisual } from '../KindTile/KindTile';
import type { VisualSource } from '../ResourceGlyph/ResourceGlyph';
import { glyphNodeOf, iconNode } from './glyphNode';

// The glyph of a completion is drawn as a node, since the list is the engine's and not React's, by the rules `ResourceGlyph` and `Icon` draw by: the visual the source holds for the item's own key, else for its type's, else the glyph meant when there is none.

afterEach(cleanup);

const sourceOf = (held: Readonly<Record<string, TileVisual>>): VisualSource => ({
  get: (key) => held[key],
  subscribe: () => () => undefined,
});

const attributesOf = (element: Element): Record<string, string> =>
  Object.fromEntries([...element.attributes].map((attribute) => [attribute.name, attribute.value]));

describe('a glyph of the registry as a node', () => {
  it.each(Object.keys(GLYPHS) as IconName[])(
    'is what `Icon` draws for %s: the same svg and the same paths, attribute for attribute',
    (name) => {
      const { container } = render(<Icon name={name} size={16} />);
      const drawn = container.querySelector('svg');
      const node = iconNode(name);

      expect(drawn).not.toBeNull();
      expect(attributesOf(node)).toEqual(attributesOf(drawn!));
      expect([...node.querySelectorAll('path')].map((path) => attributesOf(path))).toEqual(
        [...drawn!.querySelectorAll('path')].map((path) => attributesOf(path)),
      );
    },
  );
});

describe('the glyph that a reference means', () => {
  const svgOf = (slot: HTMLElement) => slot.querySelector('svg')?.getAttribute('data-ov-glyph');

  it('is the glyph that is meant when the window has no visual source, or none holds anything for it, in a slot that centres it', () => {
    const slot = glyphNodeOf(undefined)({ type: 'type:acme/widgets', fallback: 'waypoints' });

    expect(svgOf(slot)).toBe('waypoints');
    expect(
      glyphNodeOf(sourceOf({}))({
        visual: 'res:a',
        type: 'type:acme/widgets',
        fallback: 'key-round',
      })
        .querySelector('svg')
        ?.getAttribute('data-ov-glyph'),
    ).toBe('key-round');
    expect(slot.tagName).toBe('SPAN');
    expect(slot.className).not.toBe('');
  });

  it('is the generic box for a glyph the registry does not have, which must never reach the drawing', () => {
    expect(svgOf(glyphNodeOf(undefined)({ fallback: 'sparkle' as never }))).toBe('box');
    expect(svgOf(glyphNodeOf(undefined)({}))).toBe('box');
  });

  it('is the registered glyph the source holds for the key of the item itself, else for its type, in place of the one that is meant', () => {
    const source = sourceOf({
      'type:acme/widgets': { icon: 'database' },
      'res:one': { icon: 'server' },
    });
    const draw = glyphNodeOf(source);

    expect(svgOf(draw({ type: 'type:acme/widgets', fallback: 'box' }))).toBe('database');
    expect(svgOf(draw({ visual: 'res:one', type: 'type:acme/widgets', fallback: 'box' }))).toBe(
      'server',
    );
    expect(svgOf(draw({ visual: 'res:none', type: 'type:acme/widgets', fallback: 'box' }))).toBe(
      'database',
    );
    expect(svgOf(draw({ type: 'type:acme/gadgets', fallback: 'box' }))).toBe('box');
  });

  it('is the glyph that is meant when the glyph the source names is not in the registry', () => {
    expect(
      svgOf(
        glyphNodeOf(sourceOf({ 'type:acme/widgets': { icon: 'sparkle' } }))({
          type: 'type:acme/widgets',
          fallback: 'cpu',
        }),
      ),
    ).toBe('cpu');
  });

  it('is the picture of a path on the window’s own origin, as an image that is not read aloud; a picture that cannot be loaded is the glyph from then on', () => {
    const slot = glyphNodeOf(
      sourceOf({ 'type:acme/widgets': { src: '/icons/widget.svg', icon: 'database' } }),
    )({ type: 'type:acme/widgets', fallback: 'box' });
    const image = slot.querySelector('img');

    expect(image?.getAttribute('src')).toBe('/icons/widget.svg');
    expect(image?.getAttribute('alt')).toBe('');
    expect(slot.querySelector('svg')).toBeNull();

    image?.dispatchEvent(new Event('error'));
    expect(slot.querySelector('img')).toBeNull();
    expect(svgOf(slot)).toBe('database');
  });

  it('is a mask in the colour of the text for a monochrome picture, and the glyph when its image fails: a mask cannot say so itself, so an image of the same source, never drawn, does', () => {
    const probes: HTMLImageElement[] = [];
    const RealImage = globalThis.Image;
    globalThis.Image = class extends RealImage {
      constructor() {
        super();
        probes.push(this);
      }
    };
    try {
      const slot = glyphNodeOf(
        sourceOf({ 'type:acme/widgets': { src: '/icons/widget.svg', mode: 'mask' } }),
      )({ type: 'type:acme/widgets', fallback: 'cpu' });

      expect(slot.querySelector('span')?.style.maskImage).toBe('url("/icons/widget.svg")');
      expect(slot.querySelector('img')).toBeNull();
      expect(probes).toHaveLength(1);
      expect(probes[0]?.getAttribute('src')).toBe('/icons/widget.svg');

      probes[0]?.dispatchEvent(new Event('error'));
      expect(slot.querySelector('span')).toBeNull();
      expect(svgOf(slot)).toBe('cpu');
    } finally {
      globalThis.Image = RealImage;
    }
  });

  it.each([
    'https://example.test/widget.svg',
    '//example.test/widget.svg',
    'data:image/svg+xml,<svg/>',
    '/a")b',
    'icons/widget.svg',
  ])('does not draw the picture %s, which is not a path on the window’s own origin', (src) => {
    const slot = glyphNodeOf(sourceOf({ 'type:acme/widgets': { src } }))({
      type: 'type:acme/widgets',
      fallback: 'cpu',
    });

    expect(slot.querySelector('img')).toBeNull();
    expect(slot.querySelector('span')).toBeNull();
    expect(svgOf(slot)).toBe('cpu');
  });
});
