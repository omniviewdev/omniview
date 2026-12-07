import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen } from '@testing-library/react';
import type { ComponentType, ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { LinkProvider, type LinkActivation, type LinkHandler, type LinkTarget } from '../Link';
import { ResourceChip, type ResourceChipProps } from './ResourceChip';
import * as examples from './ResourceChip.examples';

// jsdom has no layout: the region of the table example is given the size of a window's main column, so that its rows are in view (as the table's own tests do).
const isRegion = (element: HTMLElement) => element.getAttribute('role') === 'region';
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return isRegion(this) ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return isRegion(this) ? 1117 : 0;
} });

const TARGET: LinkTarget = { page: 'secrets', params: { name: 'orders-credentials' } };

function handlerOf() {
  const onOpen = vi.fn<(target: LinkTarget, activation: LinkActivation) => void>();
  const handler: LinkHandler = { hrefOf: (target) => `#/${target.page}/${target.params?.name ?? ''}`, onOpen };
  return { handler, onOpen };
}

describe('ResourceChip', () => {
  describe('without a destination', () => {
    it('is one span that holds the glyph and the name, is no link and no control, and has no role, no tab stop and no title', () => {
      const { container } = render(<ResourceChip icon="key-round">orders-credentials</ResourceChip>);
      const chip = container.firstElementChild as HTMLElement;
      expect(chip.tagName).toBe('SPAN');
      expect(chip.textContent).toBe('orders-credentials');
      expect(chip).toHaveProperty('dataset.ovPart', 'resource-chip');
      expect(chip.hasAttribute('data-ov-linked')).toBe(false);
      for (const attribute of ['role', 'tabindex', 'title', 'style', 'aria-label', 'href']) {
        expect(chip.hasAttribute(attribute), attribute).toBe(false);
      }

      expect(screen.queryByRole('link')).toBeNull();
      const glyph = chip.querySelector('svg');
      expect(glyph?.getAttribute('data-ov-glyph')).toBe('key-round');
      expect(glyph?.getAttribute('data-ov-size')).toBe('12');
      expect(glyph?.getAttribute('aria-hidden')).toBe('true');
    });

    it('draws no glyph when it has none', () => {
      const { container } = render(<ResourceChip>orders-credentials</ResourceChip>);
      expect(container.querySelector('svg')).toBeNull();
    });

    it('needs no LinkProvider', () => {
      expect(() => render(<ResourceChip icon="folder" mono>/var/lib/orders</ResourceChip>)).not.toThrow();
    });

    it('carries the data-* attributes it is given on the chip, a tip among them', () => {
      const { container } = render(
        <ResourceChip icon="folder" data-testid="probe" data-ov-tip="Node disk">
          Node disk
        </ResourceChip>,
      );
      const chip = container.firstElementChild as HTMLElement;
      expect(chip.getAttribute('data-testid')).toBe('probe');
      expect(chip.getAttribute('data-ov-tip')).toBe('Node disk');
    });
  });

  describe('with a destination', () => {
    it('is one anchor around the chip, whose address is the handler\'s, named by the name', () => {
      const { handler } = handlerOf();
      const { container } = render(
        <LinkProvider handler={handler}>
          <ResourceChip icon="key-round" to={TARGET}>
            orders-credentials
          </ResourceChip>
        </LinkProvider>,
      );
      const link = screen.getByRole('link', { name: 'orders-credentials' });
      expect(link.tagName).toBe('A');
      expect(link.getAttribute('href')).toBe('#/secrets/orders-credentials');
      expect(container.querySelectorAll('a')).toHaveLength(1);
      const chip = link.firstElementChild as HTMLElement;
      expect(chip).toHaveProperty('dataset.ovPart', 'resource-chip');
      expect(chip).toHaveProperty('dataset.ovLinked', 'true');
      // the chip is the link's face and is no control of its own: the one Tab stop is the anchor
      expect(container.querySelector('button, [tabindex]')).toBeNull();
    });

    it('reports a click, and what the person did with it, to the handler', () => {
      const { handler, onOpen } = handlerOf();
      render(
        <LinkProvider handler={handler}>
          <ResourceChip to={TARGET}>orders-credentials</ResourceChip>
        </LinkProvider>,
      );
      fireEvent.click(screen.getByRole('link'), { metaKey: true });
      expect(onOpen).toHaveBeenCalledTimes(1);
      expect(onOpen).toHaveBeenCalledWith(TARGET, expect.objectContaining({ type: 'click', button: 0, metaKey: true, shiftKey: false }));
    });

    it('carries the data-* attributes it is given on the chip, and its tip also on the link and on the name: the tooltip host reads the nearest element that has one, and a focused link has no hover', () => {
      const { handler } = handlerOf();
      render(
        <LinkProvider handler={handler}>
          <ResourceChip to={TARGET} data-ov-tip="Secret orders-credentials" data-testid="probe">
            orders-credentials
          </ResourceChip>
        </LinkProvider>,
      );
      const link = screen.getByRole('link');
      const chip = screen.getByTestId('probe');
      expect(chip.parentElement).toBe(link);
      expect(chip.getAttribute('data-ov-tip')).toBe('Secret orders-credentials');
      expect(link.getAttribute('data-ov-tip')).toBe('Secret orders-credentials');
      expect(link.hasAttribute('data-testid')).toBe(false);
      expect(chip.querySelector('[data-ov-clip][data-ov-tip]')?.getAttribute('data-ov-tip')).toBe('Secret orders-credentials');
    });

    it('has no tip of its own to give when it is given none: a name that is cut still says itself', () => {
      const { handler } = handlerOf();
      render(
        <LinkProvider handler={handler}>
          <ResourceChip to={TARGET}>orders-credentials</ResourceChip>
        </LinkProvider>,
      );
      expect(document.querySelector('[data-ov-tip]')).toBeNull();
    });

    it('is a link like any other: it needs a LinkProvider', () => {
      vi.spyOn(console, 'error').mockImplementation(() => undefined);
      expect(() => render(<ResourceChip to={TARGET}>orders-credentials</ResourceChip>)).toThrow('Link needs a LinkProvider');
      vi.restoreAllMocks();
    });
  });

  it('marks the code face with a data attribute, and only when asked', () => {
    const { container, rerender } = render(<ResourceChip mono>/var/lib/orders</ResourceChip>);
    expect(container.firstElementChild).toHaveProperty('dataset.ovMono', 'true');
    rerender(<ResourceChip>/var/lib/orders</ResourceChip>);
    expect(container.firstElementChild?.hasAttribute('data-ov-mono')).toBe(false);
  });

  it('cuts a long name in the middle and keeps the end, whole to a screen reader, and leaves a short one whole', () => {
    const long = 'orders-credentials-for-the-reconciliation-worker-7x5nx';
    const { container, rerender } = render(<ResourceChip tail={8}>{long}</ResourceChip>);
    const cut = container.querySelector('[data-ov-shape="split"]');
    expect(cut?.getAttribute('data-ov-full')).toBe(long);
    expect(cut?.querySelector('[data-ov-text="er-7x5nx"]')).not.toBeNull();
    expect(container.textContent).toBe(long);
    rerender(<ResourceChip tail={8}>orders</ResourceChip>);
    expect(container.querySelector('[data-ov-shape="plain"]')?.textContent).toBe('orders');
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = ResourceChip as unknown as ComponentType<Record<string, unknown>>;
    const loose: Record<string, unknown> = { children: 'orders', 'data-testid': 'probe', className: 'restyled', style: { color: 'red' }, id: 'x', title: 'hint', role: 'button', tabIndex: 5 };
    render(<Loose {...loose} />);
    const chip = screen.getByTestId('probe');
    expect(chip.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title', 'role', 'tabindex']) {
      expect(chip.hasAttribute(attribute), attribute).toBe(false);
    }
  });

  it('has closed props: a name that is text, a glyph of the registry, a destination that is a target, no className, no style, no title', () => {
    // Types only: these are never rendered.
    const accepted: ResourceChipProps[] = [
      { children: 'orders' },
      { children: 'orders', icon: 'key-round', to: TARGET, mono: true, tail: 6 },
      { children: 'orders', icon: undefined, to: undefined, mono: undefined, tail: undefined },
    ];
    // @ts-expect-error a name is text, not an element
    const elementName: ResourceChipProps = { children: <b>orders</b> };
    // @ts-expect-error a glyph outside the registry
    const unknownGlyph: ResourceChipProps = { children: 'orders', icon: 'secret' };
    // @ts-expect-error a destination is a target of the host, not an address
    const address: ResourceChipProps = { children: 'orders', to: '#/secrets/orders' };
    // @ts-expect-error className is not a prop of a kit part
    const withClass: ResourceChipProps = { children: 'orders', className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: ResourceChipProps = { children: 'orders', style: { color: 'red' } };
    // @ts-expect-error a title is not a prop: a tooltip is the shared host's
    const withTitle: ResourceChipProps = { children: 'orders', title: 'hint' };
    // @ts-expect-error a chip has a name
    const nameless: ResourceChipProps = { icon: 'key-round' };
    expect([accepted, elementName, unknownGlyph, address, withClass, withStyle, withTitle, nameless]).toHaveLength(8);
  });
});

// The a11y matrix of the examples: what a user of assistive technology meets for each state a ResourceChip is shown in.
type Row = {
  /** The text the example reads as. */
  readonly text: string | readonly string[];
  /** The links in it, by name: each a Tab stop. */
  readonly links: readonly string[];
  /** The chips in it. */
  readonly chips: number;
};
const MATRIX: Readonly<Record<string, Row>> = {
  Static: { text: 'orders-credentials', links: [], chips: 1 },
  Linked: { text: 'orders-credentials', links: ['orders-credentials'], chips: 1 },
  WithoutGlyph: { text: 'orders-credentials', links: [], chips: 1 },
  Mono: { text: '/var/lib/orders/data', links: [], chips: 1 },
  WithTip: { text: 'orders-data', links: ['orders-data'], chips: 1 },
  Narrow: {
    text: 'orders-credentials-for-the-reconciliation-worker-7x5nx/var/lib/orders/plugins/shared/mounts/data',
    links: ['orders-credentials-for-the-reconciliation-worker-7x5nx'],
    chips: 2,
  },
  InTable: {
    // The table's own words and the chips' names, which are read in the order of the cells; the access of a row is read in words, after its code.
    text: ['Name', 'Type', 'Source', 'Mounted at', 'Access', 'ConfigMap', 'orders-config', '/etc/orders', 'Read only', 'orders-data', 'Read and write', 'Node disk', '64 MiB limit', '/tmp/scratch'],
    links: ['orders-config', 'orders-data'],
    chips: 4,
  },
};

describe('ResourceChip examples: the a11y matrix', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [exampleName, row] of Object.entries(MATRIX)) {
    const Example = (examples as Record<string, () => ReactElement>)[exampleName];
    it(`${exampleName}: ${String(row.chips)} chip${row.chips === 1 ? '' : 's'}, ${row.links.length === 0 ? 'no links' : `links to ${row.links.join(' and ')}`}`, () => {
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      expect(container.querySelectorAll('[data-ov-part="resource-chip"]')).toHaveLength(row.chips);
      expect(screen.queryAllByRole('link').map((link) => link.textContent)).toEqual([...row.links]);
      // the chip reads as its name, and nothing in it is a control but the link
      if (typeof row.text === 'string') {
        expect(container.textContent).toBe(row.text);
      } else {
        for (const fragment of row.text) {
          expect(container.textContent, fragment).toContain(fragment);
        }
      }

      for (const link of screen.queryAllByRole('link')) {
        expect(link.tabIndex).toBe(0);
        link.focus();
        expect(document.activeElement).toBe(link);
      }

      expect(container.querySelector('button, input, [title]')).toBeNull();
      // glyphs are decorative
      for (const svg of container.querySelectorAll('svg')) {
        expect(svg.getAttribute('aria-hidden')).toBe('true');
      }
    });
  }
});

// The stylesheet, as the rules it holds: jsdom lays nothing out, so what the stylesheet must say is asserted here and what a browser paints from it is probed in WebKit and Chromium.
const css = await readFile(path.join(import.meta.dirname, 'ResourceChip.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the ResourceChip stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it('is a line of text high with its 1 px edge inside the line, so a cell of a 24 px row holds it: 12/16 type, a 6 px side, the control radius, one line', () => {
    const root = rule('.root');
    expect(root['box-sizing']).toBe('border-box');
    expect(root.height).toBe('var(--ov-lh-16)');
    expect(root.border).toBe('1px solid var(--_border)');
    expect(root.padding).toBe('0 var(--ov-spacing-6)');
    expect(root['border-radius']).toBe('var(--ov-radius-control)');
    expect(root['font-size']).toBe('var(--ov-fs-12)');
    expect(root['line-height']).toBe('var(--ov-lh-16)');
    expect(root['font-weight']).toBe('400');
    expect(root['font-feature-settings']).toBe('var(--ov-font-features)');
    expect(root['white-space']).toBe('nowrap');
    expect(root['vertical-align']).toBe('top');
    expect(root['min-width']).toBe('0');
    expect(root['max-width']).toBe('100%');
  });

  it('has the quiet edge and fill of the chips, the plain text colour for a name and the link colour for a link', () => {
    const root = rule('.root');
    expect(root['--_border']).toBe('var(--ov-border-subtle)');
    expect(root['--_bg']).toBe('var(--ov-bg-inline)');
    expect(root['--_fg']).toBe('var(--ov-fg)');
    expect(rule('.root[data-ov-linked=\'true\']')['--_fg']).toBe('var(--ov-link)');
  });

  it('keeps the glyph in the icon role and never shrinks it, and draws a path in the code face', () => {
    const glyph = rule('.root > svg');
    expect(glyph.flex).toBe('none');
    expect(glyph.color).toBe('var(--ov-icon)');
    expect(rule('.root[data-ov-mono=\'true\']')['font-family']).toBe('var(--ov-font-code)');
  });

  it('answers the hover of a link with the raised edge and the hover fill over the chip\'s own fill', () => {
    const hover = rule('a:hover > .root[data-ov-linked=\'true\']');
    expect(hover['--_border']).toBe('var(--ov-border-raised)');
    expect(hover['background-image']).toBe('linear-gradient(var(--ov-hover-row), var(--ov-hover-row))');
  });
});
