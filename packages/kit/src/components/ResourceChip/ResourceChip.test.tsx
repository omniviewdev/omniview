import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { Icon, type IconName } from '../Icon';
import { LinkProvider, type LinkActivation, type LinkHandler, type PageLinkTarget } from '../Link';
import { VisualSourceProvider } from '../ResourceGlyph';
import { ResourceChip } from './ResourceChip';
import * as examples from './ResourceChip.examples';

// jsdom has no layout: the region of the table example is given the size of a window's main column, so that its rows are in view (as the table's own tests do).
const isRegion = (element: HTMLElement) => element.getAttribute('role') === 'region';
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return isRegion(this) ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return isRegion(this) ? 1117 : 0;
  },
});

const TARGET: PageLinkTarget = { page: 'documents', params: { name: 'quarterly-report' } };

function handlerOf() {
  const onOpen = vi.fn<(target: PageLinkTarget, activation: LinkActivation) => void>();
  const handler: LinkHandler = {
    hrefOf: (target) => `#/${target.page}/${target.params?.name ?? ''}`,
    onOpen,
  };
  return { handler, onOpen };
}

const chipOf = (container: HTMLElement) =>
  container.querySelector<HTMLElement>('[data-ov-part="resource-chip"]');
/** The elements that carry a tip: the tooltip host reads the nearest one to the pointer, so each must say the same. */
const tipsOf = (root: Element | null) =>
  Array.from(root?.querySelectorAll('[data-ov-tip]') ?? [], (element) =>
    element.getAttribute('data-ov-tip'),
  );

describe('as text', () => {
  it('says the kind in words before the name, so the glyph is never the only way to know it', () => {
    const { container } = render(
      <ResourceChip kind="Document" icon="scroll-text">
        budget-2026
      </ResourceChip>,
    );
    expect(chipOf(container)?.textContent).toBe('Document budget-2026');
    expect(container.querySelector('a')).toBeNull();
  });

  it('puts the tip on the chip and on its name, because the host shows the tip of the element nearest the pointer', () => {
    const { container } = render(<ResourceChip kind="Document">budget-2026</ResourceChip>);
    expect(tipsOf(container)).toEqual(['Document budget-2026', 'Document budget-2026']);
    // The chip's own element and the clipping name inside it both carry it, whatever the length of the name.
    const longer = render(<ResourceChip kind="Document">quarterly-report-7x5nx</ResourceChip>);
    expect(tipsOf(longer.container)).toEqual([
      'Document quarterly-report-7x5nx',
      'Document quarterly-report-7x5nx',
    ]);
  });

  it('has no tip of its own without a kind or a tip: a name that is cut is shown whole by the clip signal', () => {
    const { container } = render(<ResourceChip>quarterly-report-7x5nx</ResourceChip>);
    expect(tipsOf(container)).toEqual([]);
    expect(container.querySelector('[data-ov-clip]')?.getAttribute('data-ov-full')).toBe(
      'quarterly-report-7x5nx',
    );
  });

  it('starts the tip with the whole name, so a chip that is cut never has a tip that leaves the name out', () => {
    const { container } = render(
      <ResourceChip kind="Account" tip="Expires in 3 days">
        Token
      </ResourceChip>,
    );
    expect(tipsOf(container)[0]).toBe('Account Token · Expires in 3 days');
  });

  it('keeps a tip that already says the name, in any case', () => {
    const { container } = render(
      <ResourceChip tip="Access token for the account">Token</ResourceChip>,
    );
    expect(tipsOf(container)[0]).toBe('Access token for the account');
  });

  it('draws the code face for an identifier, and the glyph before the name', () => {
    const { container } = render(
      <ResourceChip mono icon="folder">
        /var/lib/reports
      </ResourceChip>,
    );
    expect(container.querySelector('[data-ov-mono="true"]')).not.toBeNull();
    expect(container.querySelector('svg')).not.toBeNull();
  });

  it('passes data attributes to its box', () => {
    render(<ResourceChip data-testid="chip">reports</ResourceChip>);
    expect(screen.getByTestId('chip').getAttribute('data-ov-part')).toBe('resource-chip');
  });
});

describe('as a link', () => {
  it('is a link named with the kind and the name, with the address of the target, in the link colour of its box', () => {
    const { handler } = handlerOf();
    render(
      <LinkProvider handler={handler}>
        <ResourceChip kind="Document" to={TARGET}>
          quarterly-report
        </ResourceChip>
      </LinkProvider>,
    );
    // The accessible name is the one the link is given: the same words as the tip.
    const link = screen.getByRole('link', { name: 'Document quarterly-report' });
    expect(link.getAttribute('href')).toBe('#/documents/quarterly-report');
    expect(link.querySelector('[data-ov-linked="true"]')).not.toBeNull();
  });

  it('carries the tip on the link too, because a focused link has no hover, and is named with the same words, so the tooltip does not describe it a second time', () => {
    const { handler } = handlerOf();
    render(
      <LinkProvider handler={handler}>
        <ResourceChip kind="Document" to={TARGET}>
          quarterly-report
        </ResourceChip>
      </LinkProvider>,
    );
    const link = screen.getByRole('link');
    expect(link.getAttribute('data-ov-tip')).toBe('Document quarterly-report');
    expect(link.getAttribute('aria-label')).toBe(link.getAttribute('data-ov-tip'));
  });

  it('has no name of its own where it has no kind and no tip: the name it shows is its name', () => {
    const { handler } = handlerOf();
    render(
      <LinkProvider handler={handler}>
        <ResourceChip to={TARGET}>quarterly-report</ResourceChip>
      </LinkProvider>,
    );
    expect(screen.getByRole('link').hasAttribute('aria-label')).toBe(false);
  });

  it('reports a click to the provider with the target, once', () => {
    const { handler, onOpen } = handlerOf();
    render(
      <LinkProvider handler={handler}>
        <ResourceChip to={TARGET}>quarterly-report</ResourceChip>
      </LinkProvider>,
    );
    fireEvent.click(screen.getByRole('link'));
    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(onOpen.mock.calls[0]?.[0]).toEqual(TARGET);
  });
});

describe('the cut', () => {
  it('is in the middle of a name by default, so its end stays whole', () => {
    const { container } = render(<ResourceChip>quarterly-report-for-the-team-7x5nx</ResourceChip>);
    expect(container.querySelector('[data-ov-shape="split"]')).not.toBeNull();
  });

  it('is at the end of a phrase, which has no distinguishing end to keep', () => {
    const { container } = render(
      <ResourceChip cut="end">Access token for the account</ResourceChip>,
    );
    expect(container.querySelector('[data-ov-shape="split"]')).toBeNull();
    expect(container.textContent).toBe('Access token for the account');
  });
});

describe('the glyph', () => {
  const lock: IconName = 'lock';
  const drawn = (element: Element | null) => element?.querySelector('svg')?.outerHTML;
  const reference = () => {
    const { container, unmount } = render(<Icon name={lock} size={12} />);
    const markup = drawn(container);
    unmount();
    return markup;
  };

  const source = (visuals: Readonly<Record<string, { readonly icon: string }>>) => ({
    get: (key: string) => visuals[key],
    subscribe: () => () => undefined,
  });

  it('is the glyph a person chose for the type, over the fallback icon', () => {
    const { container } = render(
      <VisualSourceProvider source={source({ 'type:documents': { icon: lock } })}>
        <ResourceChip icon="folder" type="type:documents">
          reports
        </ResourceChip>
      </VisualSourceProvider>,
    );
    expect(drawn(chipOf(container))).toBe(reference());
  });

  it('is the thing’s own visual over the type’s', () => {
    const { container } = render(
      <VisualSourceProvider
        source={source({ 'type:documents': { icon: 'folder' }, 'res:reports': { icon: lock } })}
      >
        <ResourceChip type="type:documents" visual="res:reports">
          reports
        </ResourceChip>
      </VisualSourceProvider>,
    );
    expect(drawn(chipOf(container))).toBe(reference());
  });

  it('falls back to the icon when no key resolves, or the glyph that resolves is not in the registry', () => {
    const plain = render(<ResourceChip icon={lock}>reports</ResourceChip>);
    const without = drawn(chipOf(plain.container));
    plain.unmount();
    const unknown = render(
      <VisualSourceProvider source={source({ 'type:documents': { icon: 'no-such-glyph' } })}>
        <ResourceChip icon={lock} type="type:documents">
          reports
        </ResourceChip>
      </VisualSourceProvider>,
    );
    expect(without).toBe(reference());
    expect(drawn(chipOf(unknown.container))).toBe(without);
  });
});

// The stylesheet, as the rules it holds: jsdom lays nothing out, so what the stylesheet must say is asserted here and what a browser paints from it is seen in WebKit and Chromium.
const css = await readFile(path.join(import.meta.dirname, 'ResourceChip.module.css'), 'utf8');

describe('the stylesheet', () => {
  it("lets the anchor of a linked chip give way to the line: a flex item keeps the width of its content, so a link in a row of chips cut a long name hard at the row's edge with no ellipsis", () => {
    expect(declarationsOf(css, 'a:has(> .root)')).toMatchObject({
      display: 'inline-block',
      'min-width': '0',
      'max-width': '100%',
    });
  });

  it('draws the ring of a linked chip 1 px off its edge, so the ring is whole inside the padding of a cell of a 24 px row', () => {
    expect(declarationsOf(css, 'a:has(> .root):focus-visible')).toMatchObject({
      'outline-offset': '1px',
    });
  });
});

describe('the examples', () => {
  it.each(Object.entries(examples))('draws %s', (_name, Example) => {
    const { container, unmount } = render(<Example />);
    expect(container.querySelectorAll('[data-ov-part="resource-chip"]').length).toBeGreaterThan(0);
    unmount();
  });
});

describe('a visual with an image', () => {
  it('draws the image in place of the glyph, and the glyph when the image fails', () => {
    const visual = { src: '/_visuals/a.png' };
    const { container } = render(
      <VisualSourceProvider source={{ get: () => visual, subscribe: () => () => undefined }}>
        <ResourceChip kind="Prometheus" icon="activity" visual="res:a">
          metrics
        </ResourceChip>
      </VisualSourceProvider>,
    );
    const image = container.querySelector('img');
    expect(image?.getAttribute('src')).toBe('/_visuals/a.png');
    expect(container.querySelector('[data-ov-glyph]')).toBeNull();
    fireEvent.error(image!);
    expect(container.querySelector('[data-ov-glyph="activity"]')).not.toBeNull();
  });
});
