import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Icon, type IconName } from '../Icon';
import { LinkProvider, type LinkActivation, type LinkHandler, type LinkTarget } from '../Link';
import { VisualSourceProvider } from '../ResourceGlyph';
import { ResourceChip } from './ResourceChip';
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

const chipOf = (container: HTMLElement) => container.querySelector<HTMLElement>('[data-ov-part="resource-chip"]');
/** The elements that carry a tip: the tooltip host reads the nearest one to the pointer, so each must say the same. */
const tipsOf = (root: Element | null) => Array.from(root?.querySelectorAll('[data-ov-tip]') ?? [], (element) => element.getAttribute('data-ov-tip'));

describe('as text', () => {
  it('says the kind in words before the name, so the glyph is never the only way to know it', () => {
    const { container } = render(
      <ResourceChip kind="Secret" icon="key-round">
        orders-tls
      </ResourceChip>,
    );
    expect(chipOf(container)?.textContent).toBe('Secret orders-tls');
    expect(container.querySelector('a')).toBeNull();
  });

  it('puts the tip on the chip and on its name, because the host shows the tip of the element nearest the pointer', () => {
    const { container } = render(<ResourceChip kind="Secret">orders-tls</ResourceChip>);
    expect(tipsOf(container)).toEqual(['Secret orders-tls', 'Secret orders-tls']);
    // The chip's own element and the clipping name inside it both carry it.
    const longer = render(<ResourceChip kind="Secret">orders-credentials-7x5nx</ResourceChip>);
    expect(tipsOf(longer.container)).toEqual(['Secret orders-credentials-7x5nx', 'Secret orders-credentials-7x5nx']);
  });

  it('has no tip of its own without a kind or a tip: a name that is cut is shown whole by the clip signal', () => {
    const { container } = render(<ResourceChip>orders-credentials-7x5nx</ResourceChip>);
    expect(tipsOf(container)).toEqual([]);
    expect(container.querySelector('[data-ov-clip]')?.getAttribute('data-ov-full')).toBe('orders-credentials-7x5nx');
  });

  it('starts the tip with the whole name, so a chip that is cut never has a tip that leaves the name out', () => {
    const { container } = render(
      <ResourceChip kind="Service account" tip="Audience vault">
        Token
      </ResourceChip>,
    );
    expect(tipsOf(container)[0]).toBe('Service account Token · Audience vault');
  });

  it('keeps a tip that already says the name, in any case', () => {
    const { container } = render(<ResourceChip tip="Service account token for deployer">Token</ResourceChip>);
    expect(tipsOf(container)[0]).toBe('Service account token for deployer');
  });

  it('draws the code face for an identifier, and the glyph before the name', () => {
    const { container } = render(
      <ResourceChip mono icon="folder">
        /var/lib/orders
      </ResourceChip>,
    );
    expect(container.querySelector('[data-ov-mono="true"]')).not.toBeNull();
    expect(container.querySelector('svg')).not.toBeNull();
  });

  it('passes data attributes to its box', () => {
    render(<ResourceChip data-testid="chip">orders</ResourceChip>);
    expect(screen.getByTestId('chip').getAttribute('data-ov-part')).toBe('resource-chip');
  });
});

describe('as a link', () => {
  it('is a link named with the kind and the name, with the address of the target, in the link colour of its box', () => {
    const { handler } = handlerOf();
    render(
      <LinkProvider handler={handler}>
        <ResourceChip kind="Secret" to={TARGET}>
          orders-credentials
        </ResourceChip>
      </LinkProvider>,
    );
    // The name a screen reader computes from the content: the kind, then the name (a browser puts a space between the two, as the kind's box is out of the flow; jsdom has no layout and does not).
    const link = screen.getByRole('link', { name: /^Secret ?orders-credentials$/ });
    expect(link.getAttribute('href')).toBe('#/secrets/orders-credentials');
    expect(link.querySelector('[data-ov-linked="true"]')).not.toBeNull();
  });

  it('carries the tip on the link too: a focused link has no hover, and the host reads the nearest tip', () => {
    const { handler } = handlerOf();
    render(
      <LinkProvider handler={handler}>
        <ResourceChip kind="Secret" to={TARGET}>
          orders-credentials
        </ResourceChip>
      </LinkProvider>,
    );
    expect(screen.getByRole('link').getAttribute('data-ov-tip')).toBe('Secret orders-credentials');
  });

  it('reports a click to the provider with the target, once', () => {
    const { handler, onOpen } = handlerOf();
    render(
      <LinkProvider handler={handler}>
        <ResourceChip to={TARGET}>orders-credentials</ResourceChip>
      </LinkProvider>,
    );
    fireEvent.click(screen.getByRole('link'));
    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(onOpen.mock.calls[0]?.[0]).toEqual(TARGET);
  });
});

describe('the cut', () => {
  it('is in the middle of a name by default, so its end stays whole', () => {
    const { container } = render(<ResourceChip>orders-credentials-for-the-worker-7x5nx</ResourceChip>);
    expect(container.querySelector('[data-ov-shape="split"]')).not.toBeNull();
  });

  it('is at the end of a phrase, which has no distinguishing end to keep', () => {
    const { container } = render(<ResourceChip cut="end">Service account token for the worker</ResourceChip>);
    expect(container.querySelector('[data-ov-shape="split"]')).toBeNull();
    expect(container.textContent).toBe('Service account token for the worker');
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

  const source = (visuals: Readonly<Record<string, { readonly icon: string }>>) => ({ get: (key: string) => visuals[key], subscribe: () => () => undefined });

  it('is the glyph a person chose for the type, over the fallback icon', () => {
    const { container } = render(
      <VisualSourceProvider source={source({ 'type:secrets': { icon: lock } })}>
        <ResourceChip icon="folder" type="type:secrets">
          orders
        </ResourceChip>
      </VisualSourceProvider>,
    );
    expect(drawn(chipOf(container))).toBe(reference());
  });

  it('is the thing’s own visual over the type’s', () => {
    const { container } = render(
      <VisualSourceProvider source={source({ 'type:secrets': { icon: 'folder' }, 'res:orders': { icon: lock } })}>
        <ResourceChip type="type:secrets" visual="res:orders">
          orders
        </ResourceChip>
      </VisualSourceProvider>,
    );
    expect(drawn(chipOf(container))).toBe(reference());
  });

  it('falls back to the icon when no key resolves, or the glyph that resolves is not in the registry', () => {
    const plain = render(<ResourceChip icon={lock}>orders</ResourceChip>);
    const without = drawn(chipOf(plain.container));
    plain.unmount();
    const unknown = render(
      <VisualSourceProvider source={source({ 'type:secrets': { icon: 'no-such-glyph' } })}>
        <ResourceChip icon={lock} type="type:secrets">
          orders
        </ResourceChip>
      </VisualSourceProvider>,
    );
    expect(without).toBe(reference());
    expect(drawn(chipOf(unknown.container))).toBe(without);
  });
});

describe('the examples', () => {
  it.each(Object.entries(examples))('draws %s', (_name, Example) => {
    const { container, unmount } = render(<Example />);
    expect(container.querySelectorAll('[data-ov-part="resource-chip"]').length).toBeGreaterThan(0);
    unmount();
  });
});
