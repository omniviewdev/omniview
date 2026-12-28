import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render } from '@testing-library/react';
import { Profiler, type ComponentType } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { ThemeProvider } from '../../theme/ThemeProvider';
import { STATUS_ROLES } from '../Status/roles';
import { PluginIcon, type PluginIconProps, type PluginIconTone } from './PluginIcon';
import * as examples from './PluginIcon.examples';

const TONES: readonly PluginIconTone[] = [
  'neutral',
  'orange',
  'green',
  'blue',
  'purple',
  'pink',
  'red',
  'teal',
  'inherit',
];
const GLYPH_OF_ROLE = {
  healthy: 'status-success',
  running: 'play',
  progress: 'loader-circle',
  attention: 'status-warning',
  error: 'status-error',
  stopped: 'circle-minus',
  info: 'status-info',
} as const;

const rootOf = (container: HTMLElement): HTMLElement => container.firstElementChild as HTMLElement;
const badgeOf = (root: HTMLElement): HTMLElement | null => root.querySelector('[data-ov-role]');
const faceOf = (root: HTMLElement): HTMLElement => root.querySelector('[data-ov-face]')!;

describe('PluginIcon', () => {
  it('is decoration with no image: a hidden span that holds the fallback glyph, in a 20 px box and the icon role', () => {
    const { container } = render(<PluginIcon fallback="package" />);
    const root = rootOf(container);
    expect(root.tagName).toBe('SPAN');
    expect(root.getAttribute('aria-hidden')).toBe('true');
    expect(root.textContent).toBe('');
    for (const attribute of ['role', 'aria-label', 'title', 'tabindex', 'style']) {
      expect(root.hasAttribute(attribute), attribute).toBe(false);
    }

    expect(root.getAttribute('data-ov-size')).toBe('20');
    expect(root.getAttribute('data-ov-tone')).toBe('neutral');
    expect(faceOf(root).getAttribute('data-ov-face')).toBe('glyph');
    expect(root.hasAttribute('data-ov-tint')).toBe(false);
    expect(root.hasAttribute('data-ov-status')).toBe(false);
    expect(root.querySelector('img')).toBeNull();
    expect(badgeOf(root)).toBeNull();
    const glyph = root.querySelector('svg');
    expect(glyph?.getAttribute('data-ov-glyph')).toBe('package');
    expect(glyph?.getAttribute('data-ov-size')).toBe('20');
    expect(root.querySelectorAll('svg')).toHaveLength(1);
  });

  it('asks for a picture that has both schemes in the scheme of the theme, and leaves every other address as it is', () => {
    const icons = (themeId: string) => (
      <ThemeProvider themeId={themeId}>
        <PluginIcon src="/_/plugins/example/icon?v=1&scheme=auto" fallback="package" />
        <PluginIcon src="/_/plugins/plain/icon?v=2" fallback="package" />
      </ThemeProvider>
    );
    const { container, rerender } = render(icons('light'));
    const asked = () =>
      [...container.querySelectorAll('img')].map((img) => img.getAttribute('src'));
    expect(asked()).toEqual([
      '/_/plugins/example/icon?v=1&scheme=light',
      '/_/plugins/plain/icon?v=2',
    ]);
    rerender(icons('void'));
    expect(asked()).toEqual([
      '/_/plugins/example/icon?v=1&scheme=dark',
      '/_/plugins/plain/icon?v=2',
    ]);
  });

  it('draws the glyph for an image that is no text, under a theme as without one', () => {
    const { container } = render(
      <ThemeProvider themeId="light">
        <PluginIcon src={4 as unknown as string} fallback="package" />
      </ThemeProvider>,
    );
    expect(container.querySelector('img')).toBeNull();
    expect(container.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('package');
  });

  it('asks in the scheme of the document’s theme from outside the provider’s tree, as a menu’s layer is', () => {
    const window = (themeId: string) => (
      <>
        <ThemeProvider themeId={themeId}>{null}</ThemeProvider>
        <PluginIcon src="/_/plugins/example/icon?v=1&scheme=auto" fallback="package" />
      </>
    );
    const { container, rerender } = render(window('light'));
    expect(container.querySelector('img')?.getAttribute('src')).toBe(
      '/_/plugins/example/icon?v=1&scheme=light',
    );
    rerender(window('void'));
    expect(container.querySelector('img')?.getAttribute('src')).toBe(
      '/_/plugins/example/icon?v=1&scheme=dark',
    );
  });

  it("draws the plugin's own image in the box, decoded off the main thread, with no commit when it loads", () => {
    const commits = vi.fn();
    const { container } = render(
      <Profiler id="icon" onRender={commits}>
        <PluginIcon src="/_/plugins/example/icon?v=0123" fallback="package" size={24} />
      </Profiler>,
    );
    const root = container.firstElementChild as HTMLElement;
    const picture = root.querySelector('img')!;
    expect(picture.getAttribute('src')).toBe('/_/plugins/example/icon?v=0123');
    expect(picture.getAttribute('alt')).toBe('');
    expect(picture.getAttribute('decoding')).toBe('async');
    expect(picture.getAttribute('draggable')).toBe('false');
    expect([picture.width, picture.height]).toEqual([24, 24]);
    expect(faceOf(root).getAttribute('data-ov-face')).toBe('image');
    expect(root.querySelector('svg')).toBeNull();

    commits.mockClear();
    fireEvent.load(picture);
    expect(commits).not.toHaveBeenCalled();
  });

  it('draws the glyph in the same box when the image cannot be loaded, and tries another image when it is given one', () => {
    const { container, rerender } = render(
      <PluginIcon src="/_/plugins/example/icon?v=1" fallback="package" />,
    );
    const root = rootOf(container);
    fireEvent.error(root.querySelector('img')!);
    expect(rootOf(container)).toBe(root);
    expect(root.querySelector('img')).toBeNull();
    expect(root.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('package');
    expect(faceOf(root).getAttribute('data-ov-face')).toBe('glyph');

    // The same image is not asked for again; another one is.
    rerender(<PluginIcon src="/_/plugins/example/icon?v=1" fallback="package" status="error" />);
    expect(root.querySelector('img')).toBeNull();
    rerender(<PluginIcon src="/_/plugins/example/icon?v=2" fallback="package" />);
    expect(root.querySelector('img')?.getAttribute('src')).toBe('/_/plugins/example/icon?v=2');
    expect(root.querySelector('svg')).toBeNull();
    expect(faceOf(root).getAttribute('data-ov-face')).toBe('image');
  });

  it.each([
    'https://assets.example.test/icon.png',
    '//assets.example.test/icon.png',
    'data:image/svg+xml;base64,PHN2Zy8+',
    'blob:https://example.test/1',
    'javascript:alert(1)',
    '/_/plugins/example/icon")',
    '/a b.svg',
    'relative/icon.svg',
    '',
  ])('never loads an image that is not a path of its own origin (%s)', (src) => {
    const { container } = render(<PluginIcon src={src} fallback="box" />);
    expect(container.querySelector('img')).toBeNull();
    expect(container.querySelector('[style]')).toBeNull();
    expect(container.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('box');
  });

  it('draws the glyph of the fallback, whatever it is, at 16 px in a 16 px box and in a tile, and at 20 px in any other box', () => {
    for (const [size, tint, glyph] of [
      [16, false, '16'],
      [20, false, '20'],
      [24, false, '20'],
      [28, false, '20'],
      [24, true, '16'],
      [28, true, '16'],
      [20, true, '16'],
    ] as const) {
      const { container, unmount } = render(
        <PluginIcon fallback="server" size={size} tint={tint} />,
      );
      expect(
        container.querySelector('svg')?.getAttribute('data-ov-glyph'),
        `${String(size)} ${String(tint)}`,
      ).toBe('server');
      expect(
        container.querySelector('svg')?.getAttribute('data-ov-size'),
        `${String(size)} ${String(tint)}`,
      ).toBe(glyph);
      unmount();
    }
  });

  it('says its tone, its size and its tint as data for its stylesheet', () => {
    for (const tone of TONES) {
      const { container, unmount } = render(
        <PluginIcon fallback="package" tone={tone} size={28} tint />,
      );
      expect(rootOf(container).getAttribute('data-ov-tone')).toBe(tone);
      expect(rootOf(container).getAttribute('data-ov-size')).toBe('28');
      expect(rootOf(container).getAttribute('data-ov-tint')).toBe('true');
      unmount();
    }
  });

  it('tints the glyph and not the image: the face says which it holds, for the stylesheet that draws the tint over a glyph only', () => {
    const { container, rerender } = render(<PluginIcon fallback="package" size={24} tint />);
    expect(faceOf(rootOf(container)).getAttribute('data-ov-face')).toBe('glyph');
    rerender(<PluginIcon src="/_/plugins/example/icon" fallback="package" size={24} tint />);
    expect(faceOf(rootOf(container)).getAttribute('data-ov-face')).toBe('image');
    expect(rootOf(container).getAttribute('data-ov-tint')).toBe('true');
  });

  describe('the status', () => {
    it.each(STATUS_ROLES)(
      'draws the glyph of the role %s as a badge, hidden from assistive technology, with the box as it was',
      (role) => {
        const { container, rerender } = render(<PluginIcon fallback="package" size={24} />);
        const root = rootOf(container);
        rerender(<PluginIcon fallback="package" size={24} status={role} />);
        expect(rootOf(container)).toBe(root);
        expect(root.getAttribute('data-ov-status')).toBe(role);
        expect(root.getAttribute('data-ov-size')).toBe('24');
        const badge = badgeOf(root)!;
        expect(badge.getAttribute('data-ov-role')).toBe(role);
        expect(badge.parentElement).toBe(root);
        const glyph = badge.querySelector('svg')!;
        expect(glyph.getAttribute('data-ov-glyph')).toBe(GLYPH_OF_ROLE[role]);
        expect(glyph.getAttribute('data-ov-icon-motion')).toBe(role === 'progress' ? 'spin' : null);
        expect(glyph.getAttribute('data-ov-size')).toBe('12');
        expect(glyph.getAttribute('aria-hidden')).toBe('true');
        expect(badge.textContent).toBe('');
        expect(root.getAttribute('aria-hidden')).toBe('true');
      },
    );

    it("overlays the plugin's own image and does not replace it: the image is the same element before, with and after the badge", () => {
      const { container, rerender } = render(
        <PluginIcon src="/_/plugins/example/icon?v=1" fallback="package" size={20} />,
      );
      const root = rootOf(container);
      const picture = root.querySelector('img')!;
      for (const status of ['error', 'progress', undefined, 'attention', undefined] as const) {
        rerender(
          <PluginIcon
            src="/_/plugins/example/icon?v=1"
            fallback="package"
            size={20}
            status={status}
          />,
        );
        expect(root.querySelector('img'), String(status)).toBe(picture);
        expect(root.querySelectorAll('img')).toHaveLength(1);
        expect(root.querySelector('svg[data-ov-glyph="package"]')).toBeNull();
        expect(badgeOf(root) === null, String(status)).toBe(status === undefined);
        expect(root.hasAttribute('data-ov-status')).toBe(status !== undefined);
      }
    });

    it('overlays a refined status without changing the image or announcing another name', () => {
      const { container, rerender } = render(
        <PluginIcon src="/_/plugins/example/icon" fallback="package" label="Service" />,
      );
      const root = rootOf(container);
      const picture = root.querySelector('img');

      rerender(
        <PluginIcon
          src="/_/plugins/example/icon"
          fallback="package"
          label="Service, failed again"
          status={{ owner: 'service', id: 'startup', refines: 'status-error' }}
        />,
      );
      expect(root.querySelector('img')).toBe(picture);
      expect(root.hasAttribute('style')).toBe(false);
      expect(root.getAttribute('aria-label')).toBe('Service, failed again');
      const badge = badgeOf(root);
      expect(badge?.hasAttribute('aria-label')).toBe(false);
      expect(badge?.style.getPropertyValue('--_status-refinement')).toBe(
        'var(--ov-plugin-service_startup)',
      );
      expect(badge?.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('status-error');
    });

    it('overlays the fallback glyph too, and a tile', () => {
      const { container } = render(
        <PluginIcon fallback="package" size={28} tint tone="teal" status="error" />,
      );
      const root = rootOf(container);
      expect(root.querySelector('svg[data-ov-glyph="package"]')).not.toBeNull();
      expect(root.querySelector('svg[data-ov-glyph="status-error"]')).not.toBeNull();
      expect(root.getAttribute('data-ov-tint')).toBe('true');
    });

    it('has the elements it says: the box holds the face and, with a state, the badge, and nothing else', () => {
      const plain = render(<PluginIcon fallback="package" />);
      expect(rootOf(plain.container).children).toHaveLength(1);
      expect(rootOf(plain.container).firstElementChild?.children).toHaveLength(1);
      plain.unmount();
      const badged = render(<PluginIcon fallback="package" status="error" />);
      expect(rootOf(badged.container).children).toHaveLength(2);
      expect(rootOf(badged.container).lastElementChild?.children).toHaveLength(1);
    });
  });

  describe('the name', () => {
    it('is an image for assistive technology when it has a label, and the badge adds nothing to what is read', () => {
      const { container } = render(
        <PluginIcon fallback="package" status="error" label="Example, failed to load" />,
      );
      const root = rootOf(container);
      expect(root.getAttribute('role')).toBe('img');
      expect(root.getAttribute('aria-label')).toBe('Example, failed to load');
      expect(root.hasAttribute('aria-hidden')).toBe(false);
      expect(badgeOf(root)?.hasAttribute('role')).toBe(false);
      expect(badgeOf(root)?.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
    });

    it('is decoration when the label is empty or only blank', () => {
      for (const label of ['', '   ']) {
        const { container, unmount } = render(<PluginIcon fallback="package" label={label} />);
        expect(rootOf(container).getAttribute('aria-hidden')).toBe('true');
        expect(rootOf(container).hasAttribute('role')).toBe(false);
        unmount();
      }
    });
  });

  it('is memoized: a parent that draws it again with the same props does not draw it again', () => {
    expect(PluginIcon).toHaveProperty('$$typeof', Symbol.for('react.memo'));
    const draws = vi.fn();
    const Probe = ({ status }: { readonly status?: PluginIconProps['status'] }) => {
      draws();
      return <PluginIcon src="/_/plugins/example/icon" fallback="package" status={status} />;
    };

    const { container, rerender } = render(<Probe status="error" />);
    const badge = badgeOf(rootOf(container));
    rerender(<Probe status="error" />);
    expect(draws).toHaveBeenCalledTimes(2);
    expect(badgeOf(rootOf(container))).toBe(badge);
  });

  it('knows no plugin and no state of one: it takes a glyph, an image and a role', () => {
    const accepted: PluginIconProps[] = [
      { fallback: 'package' },
      {
        fallback: 'box',
        src: '/_/plugins/example/icon',
        tone: 'inherit',
        size: 28,
        tint: true,
        status: 'error',
        label: 'Example',
      },
      {
        fallback: 'box',
        src: undefined,
        tone: undefined,
        size: undefined,
        tint: undefined,
        status: undefined,
        label: undefined,
      },
    ];
    // @ts-expect-error a fallback glyph is required: a plugin with no image still has a mark
    const unfounded: PluginIconProps = {};
    // @ts-expect-error a glyph outside the registry
    const unknownGlyph: PluginIconProps = { fallback: 'sparkles' };
    // @ts-expect-error a tone outside the closed set: any CSS colour is not one
    const unknownTone: PluginIconProps = { fallback: 'box', tone: 'chartreuse' };
    // @ts-expect-error a size outside the closed set
    const unknownSize: PluginIconProps = { fallback: 'box', size: 32 };
    // @ts-expect-error a state outside the roles of the design
    const unknownStatus: PluginIconProps = { fallback: 'box', status: 'failed' };
    // @ts-expect-error className is not a prop of a kit part
    const withClass: PluginIconProps = { fallback: 'box', className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: PluginIconProps = { fallback: 'box', style: { color: 'red' } };
    // @ts-expect-error a title is not a prop: a tooltip is the shared host's
    const withTitle: PluginIconProps = { fallback: 'box', title: 'hint' };
    expect([
      accepted,
      unfounded,
      unknownGlyph,
      unknownTone,
      unknownSize,
      unknownStatus,
      withClass,
      withStyle,
      withTitle,
    ]).toHaveLength(9);
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = PluginIcon as unknown as ComponentType<Record<string, unknown>>;
    const loose: Record<string, unknown> = {
      fallback: 'box',
      'data-testid': 'probe',
      className: 'restyled',
      style: { color: 'red' },
      id: 'x',
      title: 'hint',
      role: 'button',
      'aria-label': 'Item',
    };
    const { getByTestId } = render(<Loose {...loose} />);
    const root = getByTestId('probe');
    expect(root.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title', 'role', 'aria-label']) {
      expect(root.hasAttribute(attribute), attribute).toBe(false);
    }

    expect(root.getAttribute('aria-hidden')).toBe('true');
  });

  it('writes nothing to the document root: no attribute, no style, no custom property', () => {
    const root = document.documentElement;
    const before = root.getAttribute('style');
    const records: MutationRecord[] = [];
    const observer = new MutationObserver((list) => records.push(...list));
    observer.observe(root, { attributes: true });
    render(<PluginIcon fallback="package" tone="blue" status="progress" />);
    observer.disconnect();
    expect(records).toEqual([]);
    expect(root.getAttribute('style')).toBe(before);
    expect([...root.style].filter((property) => property.startsWith('--'))).toEqual([]);
  });
});

// The stylesheet, as the rules it holds (jsdom lays nothing out; a browser's layout is probed in packages/kit/probes).
const css = await readFile(path.join(import.meta.dirname, 'PluginIcon.module.css'), 'utf8');
const rule = (selector: string, within?: string) => declarationsOf(css, selector, within);

describe('the PluginIcon stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it('is a placed, fixed square that centres its face, keeps its size and aligns by its box', () => {
    expect(rule('.root')).toMatchObject({
      position: 'relative',
      display: 'inline-flex',
      'flex-shrink': '0',
      'align-items': 'center',
      'justify-content': 'center',
      'box-sizing': 'border-box',
      'vertical-align': 'middle',
      color: 'var(--_tone)',
    });
    for (const [size, badge] of [
      ['16', '8px'],
      ['20', '10px'],
      ['24', '12px'],
      ['28', '12px'],
    ] as const) {
      expect(rule(`.root[data-ov-size='${size}']`), size).toEqual({
        '--_badge': badge,
        width: `${size}px`,
        height: `${size}px`,
      });
    }
  });

  it('fills the box with its face, whatever the face holds, and contains an image whole', () => {
    expect(rule('.face')).toMatchObject({
      width: '100%',
      height: '100%',
      'border-radius': 'var(--ov-radius-control)',
    });
    expect(rule('.image')).toMatchObject({
      display: 'block',
      width: '100%',
      height: '100%',
      'object-fit': 'contain',
      'pointer-events': 'none',
    });
  });

  it('colours the fallback glyph by tone: the icon role, a hue of the design, or the surface it stands on', () => {
    expect(rule('.root')['--_tone']).toBe('var(--ov-icon)');
    for (const hue of ['orange', 'green', 'blue', 'purple', 'pink', 'red', 'teal']) {
      expect(rule(`.root[data-ov-tone='${hue}']`), hue).toEqual({
        '--_tone': `var(--ov-brand-${hue})`,
      });
    }

    expect(rule(".root[data-ov-tone='inherit']")).toEqual({ color: 'inherit' });
  });

  it('tints a glyph with 24% of its hue over the island, the neutral tile in the muted text colour, and an image over nothing', () => {
    const tint = rule(".root[data-ov-tint='true'] > .face[data-ov-face='glyph']");
    expect(tint['--_fill']).toBe('color-mix(in srgb, var(--_tone) 24%, var(--ov-bg-island))');
    expect(tint['background-color']).toBe('var(--_fill)');
    expect(rule(".root[data-ov-tint='true'][data-ov-tone='neutral']")).toEqual({
      '--_tone': 'var(--ov-fg-muted)',
    });
    expect(
      cssRules(css)
        .filter((entry) => entry.declarations['background-color'] !== undefined)
        .map((entry) => entry.selector),
    ).toEqual([".root[data-ov-tint='true'] > .face[data-ov-face='glyph']"]);
  });

  it("puts the badge on the corner, outside the layout, 2 px beyond the box, the size of the box's badge, never the pointer's target", () => {
    expect(rule('.badge')).toMatchObject({
      position: 'absolute',
      'inset-block-end': '-2px',
      'inset-inline-end': '-2px',
      width: 'var(--_badge)',
      height: 'var(--_badge)',
      'pointer-events': 'none',
    });
    expect(rule('.badge > svg[data-ov-size]')).toEqual({ width: '100%', height: '100%' });
  });

  it('cuts the corner out of the face around the badge, in either direction of writing, so the badge reads on any surface', () => {
    const cut = rule('.root[data-ov-status] > .face')['mask-image'];
    expect(cut).toContain('radial-gradient(');
    expect(cut).toContain(
      'calc(100% + 2px - var(--_badge) / 2) calc(100% + 2px - var(--_badge) / 2)',
    );
    expect(cut).toContain('transparent calc(var(--_badge) / 2 + var(--_gap))');
    expect(cut).toContain('currentcolor calc(var(--_badge) / 2 + var(--_gap) + 0.5px)');
    const rtl = rule('.root[data-ov-status]:dir(rtl) > .face')['mask-image'];
    expect(rtl).toContain('calc(var(--_badge) / 2 - 2px) calc(100% + 2px - var(--_badge) / 2)');
    expect(rule('.root')['--_gap']).toBe('2px');
  });

  it('draws the loader thick at badge size', () => {
    expect(rule(".badge[data-ov-role='progress'] path")).toEqual({ 'stroke-width': '3' });
  });
});

describe('PluginIcon brand mark', () => {
  it('draws the mark of the brand in place of the glyph while there is no image, over no tint, in the box of the icon', () => {
    const { container } = render(
      <PluginIcon brand="postgresql" fallback="package" size={24} tint tone="blue" />,
    );
    const root = rootOf(container);
    expect(faceOf(root).getAttribute('data-ov-face')).toBe('brand');
    expect(root.querySelector('svg')).toBeNull();
    const mark = root.querySelector('[data-ov-brand]')!;
    expect(mark.getAttribute('data-ov-brand')).toBe('postgresql');
    expect(mark.getAttribute('data-ov-size')).toBe('24');
    expect(root.querySelectorAll('img')).toHaveLength(2);
    expect(root.getAttribute('aria-hidden')).toBe('true');
  });

  it("is the plugin's own image first, and the mark where the image cannot be loaded, and never the glyph of a brand the kit has", () => {
    const { container } = render(
      <PluginIcon src="/_/plugins/postgresql/icon?v=1" brand="postgresql" fallback="package" />,
    );
    const root = rootOf(container);
    expect(faceOf(root).getAttribute('data-ov-face')).toBe('image');
    fireEvent.error(root.querySelector('img')!);
    expect(faceOf(root).getAttribute('data-ov-face')).toBe('brand');
    expect(root.querySelector('svg')).toBeNull();
  });

  it('draws the glyph for a brand the kit has no mark for, and for none', () => {
    for (const brand of ['unlisted-brand', '', undefined]) {
      const { container, unmount } = render(<PluginIcon brand={brand} fallback="package" />);
      expect(faceOf(rootOf(container)).getAttribute('data-ov-face'), String(brand)).toBe('glyph');
      expect(container.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('package');
      unmount();
    }
  });

  it('is drawn at the largest mark of the scale in the box of 28, which is the box of 24 with room', () => {
    const { container } = render(<PluginIcon brand="postgresql" fallback="database" size={28} />);
    expect(container.querySelector('[data-ov-brand]')?.getAttribute('data-ov-size')).toBe('24');
  });
});

describe('the examples', () => {
  it.each(Object.entries(examples))('draws %s', (_name, Example) => {
    const { container, unmount } = render(<Example />);
    expect(container.querySelectorAll('[data-ov-face]').length).toBeGreaterThan(0);
    for (const face of container.querySelectorAll('[data-ov-face]')) {
      expect(face.querySelector('svg, img')).not.toBeNull();
    }

    unmount();
  });

  it('shows a state of the badge on every example that names one, and the glyph of a plugin that has no image in all', () => {
    const { container } = render(<examples.Statuses />);
    expect(container.querySelectorAll('[data-ov-status]')).toHaveLength(28);
    expect(
      [...container.querySelectorAll('[data-ov-status]')].map((root) =>
        root.getAttribute('data-ov-status'),
      ),
    ).toEqual(
      Array.from({ length: 4 }, () => [
        'error',
        'progress',
        'attention',
        'stopped',
        'info',
        'healthy',
        'running',
      ]).flat(),
    );
  });
});
