import { fireEvent, render } from '@testing-library/react';
import type { ComponentType } from 'react';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import * as examples from './Icon.examples';
import { GLYPHS, type IconName } from './glyphs';
import { Icon, type IconProps } from './Icon';

const names = Object.keys(GLYPHS) as IconName[];

describe('Icon', () => {
  it('distinguishes a snapshot, ongoing work and a single change without changing the glyph', async () => {
    const { container, rerender } = render(<Icon name="loader-circle" />);
    const svg = container.querySelector('svg')!;
    expect(svg.hasAttribute('data-ov-icon-motion')).toBe(false);
    const css = await readFile(path.join(import.meta.dirname, 'Icon.module.css'), 'utf8');
    rerender(<Icon name="loader-circle" motion="spin" />);
    expect(svg.getAttribute('data-ov-icon-motion')).toBe('spin');
    const spin = '.root[data-ov-icon-motion=\'spin\'] > *';
    expect(declarationsOf(css, `:where(:root:not([data-ov-motion='reduced'])) ${spin}`).animation).toContain('infinite');
    const reduced = ':where(:root:not([data-ov-motion=\'normal\']))';
    expect(declarationsOf(css, `${reduced} ${spin}`, 'prefers-reduced-motion: reduce').animation).toBe('none');
    expect(declarationsOf(css, `${reduced} .pulse`, 'prefers-reduced-motion: reduce')['animation-duration']).toBe('0s');

    rerender(<Icon name="loader-circle" motion="pulse" />);
    const artwork = svg.firstElementChild!;
    const active = artwork.getAttribute('class');
    const prefixed = !('AnimationEvent' in window) && 'WebkitAnimation' in document.documentElement.style;
    fireEvent(artwork, new Event(prefixed ? 'webkitAnimationEnd' : 'animationend', { bubbles: true }));
    rerender(<Icon name="loader-circle" motion="pulse" />);
    expect(artwork.getAttribute('class')).not.toBe(active);
    expect(svg.querySelector('path')?.getAttribute('d')).toBe(GLYPHS['loader-circle'].layers[0]?.d);
  });

  it('is a decorative svg: hidden from assistive technology, no role, no name, no title', () => {
    const { container } = render(<Icon name="refresh" />);
    const svg = container.querySelector('svg');
    expect(svg).not.toBeNull();
    expect(svg?.getAttribute('aria-hidden')).toBe('true');
    expect(svg?.hasAttribute('role')).toBe(false);
    expect(svg?.hasAttribute('aria-label')).toBe(false);
    expect(svg?.hasAttribute('tabindex')).toBe(false);
    expect(svg?.hasAttribute('title')).toBe(false);
    expect(container.querySelector('title')).toBeNull();
    expect(container.textContent).toBe('');
  });

  it('draws at 16 unless it is told 12, 20 or 24, on the artboard of its glyph', () => {
    const { container, rerender } = render(<Icon name="refresh" />);
    expect(container.querySelector('svg')).toHaveProperty('dataset.ovSize', '16');
    expect(container.querySelector('svg')?.getAttribute('viewBox')).toBe('0 0 16 16');
    rerender(<Icon name="box" size={12} />);
    expect(container.querySelector('svg')).toHaveProperty('dataset.ovSize', '12');
    expect(container.querySelector('svg')?.getAttribute('viewBox')).toBe('0 0 24 24');
    rerender(<Icon name="plus" size={20} />);
    expect(container.querySelector('svg')).toHaveProperty('dataset.ovSize', '20');
    expect(container.querySelector('svg')?.getAttribute('viewBox')).toBe('0 0 16 16');
    // The rail's glyph: 24 px, on the artboard of its glyph like the others.
    rerender(<Icon name="box" size={24} />);
    expect(container.querySelector('svg')).toHaveProperty('dataset.ovSize', '24');
    expect(container.querySelector('svg')?.getAttribute('viewBox')).toBe('0 0 24 24');
  });

  it('draws every per-kind glyph (G1) at the three sizes of the scale, on the 24 artboard', () => {
    const kinds: IconName[] = [
      'activity', 'arrow-up-wide-narrow', 'blocks', 'brick-wall', 'calendar-clock', 'clipboard-check', 'cpu', 'database', 'file-cog', 'gauge', 'globe', 'hard-drive',
      'hard-drive-download', 'hourglass', 'key-round', 'layout-template', 'list-ordered', 'network', 'repeat', 'rocket', 'ruler', 'scaling', 'server-cog', 'settings-2',
      'shield', 'shield-check', 'split', 'target', 'umbrella', 'waypoints',
    ];
    for (const name of kinds) {
      for (const size of [12, 16, 20] as const) {
        const { container, unmount } = render(<Icon name={name} size={size} />);
        const svg = container.querySelector('svg');
        expect(svg?.getAttribute('data-ov-glyph'), name).toBe(name);
        expect(svg?.getAttribute('viewBox'), name).toBe('0 0 24 24');
        expect(svg?.getAttribute('data-ov-size'), name).toBe(String(size));
        const paths = [...container.querySelectorAll('path')];
        expect(paths.length, name).toBe(GLYPHS[name].layers.length);
        for (const path of paths) {
          expect(path.getAttribute('d'), name).toMatch(/^M/);
          expect(path.getAttribute('stroke'), name).toBe('currentColor');
          expect(path.getAttribute('stroke-width'), name).toBe('2');
        }

        unmount();
      }
    }
  });

  it('draws the six notification centre glyphs (O1b-2) at the three sizes of the scale, each on its own artboard', () => {
    const centre: ReadonlyArray<readonly [IconName, 16 | 24]> = [['bell', 16], ['bell-off', 24], ['check-check', 24], ['list-filter', 24], ['trash', 16], ['undo', 16]];
    for (const [name, box] of centre) {
      for (const size of [12, 16, 20] as const) {
        const { container, unmount } = render(<Icon name={name} size={size} />);
        const svg = container.querySelector('svg');
        expect(svg?.getAttribute('data-ov-glyph'), name).toBe(name);
        expect(svg?.getAttribute('viewBox'), name).toBe(`0 0 ${box} ${box}`);
        expect(svg?.getAttribute('data-ov-size'), name).toBe(String(size));
        const paths = [...container.querySelectorAll('path')];
        expect(paths.length, name).toBe(GLYPHS[name].layers.length);
        for (const path of paths) {
          expect(path.getAttribute('d'), name).toMatch(/^M/);
        }

        unmount();
      }
    }
  });

  it('draws the seven glyphs of G3 at the three sizes of the scale, each on its own artboard, the Int UI ones as one even-odd ink fill', () => {
    const asked: ReadonlyArray<readonly [IconName, 16 | 24]> = [
      ['circle-check', 24], ['external-link', 16], ['filter-x', 24], ['paste', 16], ['select-all', 24], ['triangle-alert', 16], ['whole-word', 24],
    ];
    for (const [name, box] of asked) {
      for (const size of [12, 16, 20] as const) {
        const { container, unmount } = render(<Icon name={name} size={size} />);
        const svg = container.querySelector('svg');
        expect(svg?.getAttribute('data-ov-glyph'), name).toBe(name);
        expect(svg?.getAttribute('viewBox'), name).toBe(`0 0 ${box} ${box}`);
        expect(svg?.getAttribute('data-ov-size'), name).toBe(String(size));
        expect(container.querySelectorAll('path').length, name).toBe(1);
        if (box === 16) {
          expect(container.querySelector('path')?.getAttribute('fill-rule'), name).toBe('evenodd');
        }

        unmount();
      }
    }
  });

  it('draws the eleven glyphs of the shell (G2) at the three sizes of the scale, each on its own artboard, and the screen of the terminal and the gear with the paints of their artwork', () => {
    const shell: ReadonlyArray<readonly [IconName, 16 | 24]> = [
      ['beaker', 24], ['code', 24], ['package', 24], ['paintbrush', 24], ['power', 24], ['power-off', 24], ['puzzle', 24], ['rotate-ccw', 24], ['rotate-cw', 24], ['settings', 16], ['square-terminal', 16],
    ];
    for (const [name, box] of shell) {
      for (const size of [12, 16, 20] as const) {
        const { container, unmount } = render(<Icon name={name} size={size} />);
        const svg = container.querySelector('svg');
        expect(svg?.getAttribute('data-ov-glyph'), name).toBe(name);
        expect(svg?.getAttribute('viewBox'), name).toBe(`0 0 ${box} ${box}`);
        expect(svg?.getAttribute('data-ov-size'), name).toBe(String(size));
        expect(container.querySelectorAll('path').length, name).toBe(GLYPHS[name].layers.length);
        unmount();
      }
    }

    const screen = render(<Icon name="square-terminal" />).container.querySelectorAll('path');
    expect(screen[0]?.getAttribute('fill')).toBe('#43454A');
    expect(screen[0]?.getAttribute('stroke')).toBe('currentColor');
    expect(screen[1]?.getAttribute('stroke-width')).toBe('1.2');
    const gear = render(<Icon name="settings" />).container.querySelector('path[fill-rule="evenodd"]');
    expect(gear?.getAttribute('fill')).toBe('currentColor');
    expect(gear?.getAttribute('stroke')).toBeNull();
  });

  it('names the glyph it draws, for the stylesheet and for tests', () => {
    const { container } = render(<Icon name="chevron-down" />);
    expect(container.querySelector('svg')).toHaveProperty('dataset.ovGlyph', 'chevron-down');
  });

  it('is exactly one svg and one path per layer, for every glyph', () => {
    for (const name of names) {
      const { container, unmount } = render(<Icon name={name} />);
      expect(container.querySelectorAll('*').length, name).toBe(1 + GLYPHS[name].layers.length);
      expect(container.querySelectorAll('svg').length, name).toBe(1);
      expect(container.querySelectorAll('path').length, name).toBe(GLYPHS[name].layers.length);
      unmount();
    }
  });

  it('paints ink with currentColor, a role through the stylesheet, and a literal colour as itself', () => {
    const ink = render(<Icon name="close" />).container.querySelector('path');
    expect(ink?.getAttribute('stroke')).toBe('currentColor');
    expect(ink?.getAttribute('fill')).toBe('none');
    expect(ink?.hasAttribute('data-ov-stroke')).toBe(false);

    const chevron = render(<Icon name="chevron-down" />).container.querySelector('path');
    expect(chevron?.getAttribute('data-ov-stroke')).toBe('chevron');
    expect(chevron?.hasAttribute('stroke')).toBe(false);
    expect(chevron?.getAttribute('fill')).toBe('none');

    const success = render(<Icon name="status-success" />).container.querySelectorAll('path');
    expect(success[0]?.getAttribute('data-ov-fill')).toBe('success');
    expect(success[0]?.hasAttribute('fill')).toBe(false);
    expect(success[1]?.getAttribute('stroke')).toBe('#FFFFFF');
    expect(success[1]?.getAttribute('stroke-width')).toBe('2');
    expect(success[1]?.getAttribute('stroke-linecap')).toBe('round');
    expect(success[1]?.getAttribute('stroke-linejoin')).toBe('round');

    const play = render(<Icon name="play" />).container.querySelector('path');
    expect(play?.getAttribute('fill')).toBe('#253627');
    expect(play?.getAttribute('data-ov-stroke')).toBe('success');
  });

  it('keeps the even-odd rule of the artwork that needs it', () => {
    const arrow = render(<Icon name="arrow-up" />).container.querySelector('path');
    expect(arrow?.getAttribute('fill-rule')).toBe('evenodd');
    const close = render(<Icon name="close" />).container.querySelector('path');
    expect(close?.hasAttribute('fill-rule')).toBe(false);
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = Icon as unknown as ComponentType<Record<string, unknown>>;
    const loose: Record<string, unknown> = { name: 'check', 'data-testid': 'probe', className: 'restyled', style: { color: 'red' }, onClick: () => undefined, id: 'x' };
    const { getByTestId } = render(<Loose {...loose} />);
    const svg = getByTestId('probe');
    expect(svg.getAttribute('class')).not.toContain('restyled');
    expect(svg.hasAttribute('style')).toBe(false);
    expect(svg.hasAttribute('id')).toBe(false);
  });

  it('has closed props: a glyph of the registry, a size of the scale, no className, no style', () => {
    // Types only: a glyph that is not in the registry has nothing to draw, so these are never rendered.
    const accepted: IconProps[] = [{ name: 'refresh' }, { name: 'refresh', size: 12 }, { name: 'refresh', size: 20 }, { name: 'refresh', size: 24 }, { name: 'refresh', 'data-testid': 'probe' }];
    // @ts-expect-error a name outside the registry
    const unknownName: IconProps = { name: 'sparkles' };
    // @ts-expect-error a size outside the scale
    const unknownSize: IconProps = { name: 'refresh', size: 28 };
    // @ts-expect-error className is not a prop of a kit part
    const withClass: IconProps = { name: 'refresh', className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: IconProps = { name: 'refresh', style: { color: 'red' } };
    // @ts-expect-error a glyph needs a name
    const nameless: IconProps = {};
    expect([accepted, unknownName, unknownSize, withClass, withStyle, nameless]).toHaveLength(6);
  });

  it('writes nothing to the document root', () => {
    const root = document.documentElement;
    const before = root.getAttribute('style');
    const records: MutationRecord[] = [];
    const observer = new MutationObserver((list) => records.push(...list));
    observer.observe(root, { attributes: true });
    render(<Icon name="refresh" />);
    observer.disconnect();
    expect(records).toEqual([]);
    expect(root.getAttribute('style')).toBe(before);
    expect([...root.style].filter((property) => property.startsWith('--'))).toEqual([]);
  });

  it('has a stylesheet rule for each size, each role a glyph paints with, and no pointer events', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'Icon.module.css'), 'utf8');
    for (const size of ['12', '16', '20']) {
      expect(css).toContain(`[data-ov-size='${size}']`);
    }

    expect(css).toMatch(/pointer-events:\s*none/);
    const used = new Set<string>();
    for (const name of names) {
      for (const layer of GLYPHS[name].layers) {
        for (const [property, paint] of [['fill', layer.fill], ['stroke', layer.stroke]] as const) {
          if (paint !== undefined && paint !== 'ink' && !paint.startsWith('#')) {
            used.add(`${property}:${paint}`);
          }
        }
      }
    }

    expect(used.size).toBeGreaterThan(0);
    for (const entry of used) {
      const [property, role] = entry.split(':');
      expect(css, entry).toContain(`[data-ov-${property}='${role}']`);
    }
  });
});

describe('Icon examples', () => {
  it('render without a warning, and every glyph of the registry is shown in AllGlyphs', () => {
    for (const [name, Example] of Object.entries(examples)) {
      const { container, unmount } = render(<Example />);
      expect(container.querySelectorAll('svg').length, name).toBeGreaterThan(0);
      unmount();
    }

    const { container } = render(<examples.AllGlyphs />);
    const drawn = [...container.querySelectorAll('svg')].map((svg) => svg.getAttribute('data-ov-glyph'));
    expect(new Set(drawn)).toEqual(new Set(names));
  });

  it('keep every icon decorative', () => {
    for (const [name, Example] of Object.entries(examples)) {
      const { container, unmount } = render(<Example />);
      for (const svg of container.querySelectorAll('svg')) {
        expect(svg.getAttribute('aria-hidden'), name).toBe('true');
      }

      unmount();
    }
  });
});
