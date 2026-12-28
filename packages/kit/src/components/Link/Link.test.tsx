import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { Activity, Profiler, type ComponentType, type ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { rootWrites } from '../../../scripts/rootWrites.ts';
import {
  Link,
  LinkProvider,
  type LinkActivation,
  type LinkedResource,
  type LinkHandler,
  type LinkProps,
  type PageLinkTarget,
  type ResourceLinkHandler,
} from './Link';
import * as examples from './Link.examples';

const TARGET: PageLinkTarget = { page: 'items', params: { name: 'orders-api' } };

function handlerOf() {
  const onOpen = vi.fn<(target: PageLinkTarget, activation: LinkActivation) => void>();
  const hrefOf = vi.fn((target: PageLinkTarget) => `#/${target.page}/${target.params?.name ?? ''}`);
  const handler: LinkHandler = { hrefOf, onOpen };
  return { handler, onOpen, hrefOf };
}

const FACTS = {
  type: 'click',
  button: 0,
  metaKey: false,
  ctrlKey: false,
  shiftKey: false,
  altKey: false,
};

function renderLink(props: Partial<LinkProps> = {}) {
  const parts = handlerOf();
  const view = render(
    <LinkProvider handler={parts.handler}>
      <Link to={TARGET} {...props}>
        orders-api
      </Link>
    </LinkProvider>,
  );
  return { ...parts, ...view, link: screen.getByRole('link', { name: 'orders-api' }) };
}

describe('Link', () => {
  it("is one native anchor, whose address is the handler's, a Tab stop, with no title and no target", () => {
    const { link, container, hrefOf } = renderLink();
    expect(link.tagName).toBe('A');
    expect(link.getAttribute('href')).toBe('#/items/orders-api');
    expect(hrefOf).toHaveBeenCalledWith(TARGET);
    expect(link.getAttribute('data-ov-part')).toBe('link');
    expect(link.textContent).toBe('orders-api');
    // WebKit leaves a link with no tabindex out of the Tab order.
    expect(link.getAttribute('tabindex')).toBe('0');
    for (const attribute of ['title', 'target', 'rel', 'style', 'role', 'aria-label']) {
      expect(link.hasAttribute(attribute), attribute).toBe(false);
    }

    expect(link.hasAttribute('data-ov-mono')).toBe(false);
    expect(container.querySelectorAll('*')).toHaveLength(1);
  });

  it('follows the handler: another target is another address', () => {
    const parts = handlerOf();
    const { rerender } = render(
      <LinkProvider handler={parts.handler}>
        <Link to={{ page: 'groups', params: { name: 'north-yard' } }}>north-yard</Link>
      </LinkProvider>,
    );
    expect(screen.getByRole('link').getAttribute('href')).toBe('#/groups/north-yard');
    rerender(
      <LinkProvider handler={parts.handler}>
        <Link to={{ page: 'groups' }}>groups</Link>
      </LinkProvider>,
    );
    expect(screen.getByRole('link').getAttribute('href')).toBe('#/groups/');
  });

  it('marks the code face with a data attribute, and only when asked', () => {
    const { link, rerender, handler } = renderLink({ mono: true });
    expect(link).toHaveProperty('dataset.ovMono', 'true');
    rerender(
      <LinkProvider handler={handler}>
        <Link to={TARGET} mono={false}>
          orders-api
        </Link>
      </LinkProvider>,
    );
    expect(screen.getByRole('link').hasAttribute('data-ov-mono')).toBe(false);
  });

  describe('activation', () => {
    it("hands a plain left click to the handler as facts, and stops the platform's own navigation", () => {
      const { link, onOpen } = renderLink();
      const stopped = !fireEvent.click(link);
      expect(stopped).toBe(true);
      expect(onOpen).toHaveBeenCalledTimes(1);
      expect(onOpen).toHaveBeenCalledWith(TARGET, FACTS);
    });

    it('tells the modifiers a click carried, each on its own', () => {
      const { link, onOpen } = renderLink();
      fireEvent.click(link, { metaKey: true });
      fireEvent.click(link, { ctrlKey: true });
      fireEvent.click(link, { shiftKey: true });
      fireEvent.click(link, { altKey: true });
      fireEvent.click(link, { metaKey: true, shiftKey: true });
      expect(onOpen.mock.calls.map(([, activation]) => activation)).toEqual([
        { ...FACTS, metaKey: true },
        { ...FACTS, ctrlKey: true },
        { ...FACTS, shiftKey: true },
        { ...FACTS, altKey: true },
        { ...FACTS, metaKey: true, shiftKey: true },
      ]);
    });

    it("treats Enter as the platform's click of detail 0, with the modifiers it carried", () => {
      const { link, onOpen } = renderLink();
      fireEvent.click(link, { detail: 0, ctrlKey: true });
      expect(onOpen).toHaveBeenCalledTimes(1);
      expect(onOpen).toHaveBeenCalledWith(TARGET, { ...FACTS, ctrlKey: true });
    });

    it('opens on a middle click (auxclick, button 1), and the platform does not open its own tab', () => {
      const { link, onOpen } = renderLink();
      const stopped = !fireEvent(
        link,
        new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 1 }),
      );
      expect(stopped).toBe(true);
      expect(onOpen).toHaveBeenCalledTimes(1);
      expect(onOpen).toHaveBeenCalledWith(TARGET, { ...FACTS, type: 'auxclick', button: 1 });
    });

    it('prevents the autoscroll of a middle press, and leaves every other press alone', () => {
      const { link } = renderLink();
      expect(fireEvent.mouseDown(link, { button: 1 })).toBe(false);
      expect(fireEvent.mouseDown(link, { button: 0 })).toBe(true);
      expect(fireEvent.mouseDown(link, { button: 2 })).toBe(true);
    });

    it('leaves a right click to the platform: no call, no prevented default', () => {
      const { link, onOpen } = renderLink();
      expect(fireEvent.contextMenu(link, { button: 2 })).toBe(true);
      expect(
        fireEvent(link, new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 2 })),
      ).toBe(true);
      expect(onOpen).not.toHaveBeenCalled();
    });

    it('does not take a click that something else already took, and never calls twice for one activation', () => {
      const parts = handlerOf();
      render(
        <LinkProvider handler={parts.handler}>
          <div
            onClickCapture={(event) => {
              if ((event.target as HTMLElement).dataset.taken === 'true') {
                event.preventDefault();
              }
            }}
          >
            <Link to={TARGET} data-taken="true">
              taken
            </Link>
            <Link to={TARGET}>orders-api</Link>
          </div>
        </LinkProvider>,
      );
      fireEvent.click(screen.getByRole('link', { name: 'taken' }));
      expect(parts.onOpen).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole('link', { name: 'orders-api' }));
      expect(parts.onOpen).toHaveBeenCalledTimes(1);
    });

    it("lets a click inside it that a child took stay the child's", () => {
      const parts = handlerOf();
      render(
        <LinkProvider handler={parts.handler}>
          <Link to={TARGET}>
            <span
              data-testid="inner"
              onClick={(event) => {
                event.preventDefault();
              }}
            >
              inner
            </span>
          </Link>
        </LinkProvider>,
      );
      fireEvent.click(screen.getByTestId('inner'));
      expect(parts.onOpen).not.toHaveBeenCalled();
    });

    it('still bubbles its click to a parent that listens, so a row keeps its own rule about the controls inside it', () => {
      const parts = handlerOf();
      const row = vi.fn();
      render(
        <LinkProvider handler={parts.handler}>
          <div onClick={row}>
            <Link to={TARGET}>orders-api</Link>
          </div>
        </LinkProvider>,
      );
      fireEvent.click(screen.getByRole('link'));
      expect(parts.onOpen).toHaveBeenCalledTimes(1);
      expect(row).toHaveBeenCalledTimes(1);
    });
  });

  it('throws a TypeError named for what is missing when there is no provider', () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    try {
      expect(() => render(<Link to={TARGET}>orders-api</Link>)).toThrow(
        new TypeError('Link needs a LinkProvider'),
      );
      expect(() => render(<Link to={TARGET}>orders-api</Link>)).toThrow(TypeError);
    } finally {
      quiet.mockRestore();
    }
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = Link as unknown as ComponentType<Record<string, unknown>>;
    const loose: Record<string, unknown> = {
      to: TARGET,
      children: 'orders-api',
      'data-testid': 'probe',
      className: 'restyled',
      style: { color: 'red' },
      id: 'x',
      title: 'hint',
      href: '#elsewhere',
      target: '_blank',
      role: 'button',
      tabIndex: 5,
    };
    render(
      <LinkProvider handler={handlerOf().handler}>
        <Loose {...loose} />
      </LinkProvider>,
    );
    const link = screen.getByTestId('probe');
    expect(link.getAttribute('class')).not.toContain('restyled');
    expect(link.getAttribute('href')).toBe('#/items/orders-api');
    for (const attribute of ['style', 'id', 'title', 'target', 'role']) {
      expect(link.hasAttribute(attribute), attribute).toBe(false);
    }

    expect(link.getAttribute('tabindex')).toBe('0');
  });

  it('has closed props: a target, children, mono; no className, no style, no title, no href of its own', () => {
    // Types only: these are never rendered.
    const accepted: LinkProps[] = [
      { to: TARGET, children: 'orders-api' },
      { to: { page: 'items' }, children: 'orders-api', mono: true },
      { to: { page: 'items', params: undefined }, children: 'orders-api', mono: undefined },
    ];
    // @ts-expect-error className is not a prop of a kit part
    const withClass: LinkProps = { to: TARGET, children: 'x', className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: LinkProps = { to: TARGET, children: 'x', style: { color: 'red' } };
    // @ts-expect-error a title is not a prop: a tooltip is the shared host's
    const withTitle: LinkProps = { to: TARGET, children: 'x', title: 'hint' };
    // @ts-expect-error the address is the handler's, not the link's
    const withHref: LinkProps = { to: TARGET, children: 'x', href: '#x' };
    // @ts-expect-error a link goes to a target
    const noTarget: LinkProps = { children: 'x' };
    // @ts-expect-error a target is a page, not a string
    const textTarget: LinkProps = { to: 'items', children: 'x' };
    // @ts-expect-error the parameters of a target are text
    const numberParams: LinkProps = { to: { page: 'items', params: { count: 3 } }, children: 'x' };
    expect([
      accepted,
      withClass,
      withStyle,
      withTitle,
      withHref,
      noTarget,
      textTarget,
      numberParams,
    ]).toHaveLength(8);
  });

  it('writes nothing to the document root: no attribute, no style, no custom property', () => {
    const root = document.documentElement;
    const before = root.getAttribute('style');
    const writes = rootWrites(() => {
      const { link } = renderLink({ mono: true });
      fireEvent.click(link);
    });
    expect(writes).toEqual([]);
    expect(root.getAttribute('style')).toBe(before);
    expect([...root.style].filter((property) => property.startsWith('--'))).toEqual([]);
  });
});

// The a11y matrix of the examples: what a user of assistive technology meets for each state a Link is shown in.
type Row = {
  /** The links in the example, by name. */
  readonly links: readonly string[];
  /** The text the example reads as. */
  readonly text: string;
  readonly mono?: boolean;
};
const MATRIX: Readonly<Record<string, Row>> = {
  InSentence: { links: ['north-yard'], text: 'Owned by thenorth-yardgroup, which runs it.' },
  Mono: { links: ['orders-api-7d8c6f49b-x7k2m'], text: 'orders-api-7d8c6f49b-x7k2m', mono: true },
  ClippedByNarrowBox: {
    links: ['orders-reconciliation-worker-6f9d8b7c5d-x7k2m'],
    text: 'orders-reconciliation-worker-6f9d8b7c5d-x7k2m',
  },
  ShortInNarrowBox: { links: ['orders-api'], text: 'orders-api' },
  ReportsItsActivation: { links: ['orders-api'], text: 'orders-apiNothing opened yet.' },
};

describe('a link to a resource', () => {
  const GADGET: LinkedResource = {
    plugin: 'acme',
    connection: 'north',
    reference: {
      address: {
        provider: 'acme',
        type: 'gadgets',
        scope: [{ dimension: 'bay', value: 'east' }],
        id: 'bolt',
      },
    },
  };

  function resourceHost(
    hrefOf: ResourceLinkHandler['hrefOf'] = ({ plugin, reference }) =>
      `#/${plugin}/gadget?name=${reference.address.id}`,
  ) {
    const onOpen = vi.fn<ResourceLinkHandler['onOpen']>();
    const onPage = vi.fn<LinkHandler['onOpen']>();
    const onIntent = vi.fn<NonNullable<LinkHandler['onIntent']>>();
    const handler: LinkHandler = {
      hrefOf: (target) => `#/${target.page}`,
      onOpen: onPage,
      onIntent,
      resources: { hrefOf, onOpen },
    };
    return { handler, onOpen, onPage, onIntent };
  }

  it("is an anchor at the address the host gives the resource, and its click goes to the host's resource handler as facts, never to its page handler", () => {
    const { handler, onOpen, onPage } = resourceHost();
    render(
      <LinkProvider handler={handler}>
        <Link to={{ resource: GADGET }}>bolt</Link>
      </LinkProvider>,
    );
    const link = screen.getByRole('link', { name: 'bolt' });

    expect(link.getAttribute('href')).toBe('#/acme/gadget?name=bolt');
    expect(fireEvent.click(link, { metaKey: true })).toBe(false);
    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(onOpen).toHaveBeenCalledWith(GADGET, { ...FACTS, metaKey: true });
    expect(onPage).not.toHaveBeenCalled();
  });

  it('opens on a middle click as a link to a page does', () => {
    const { handler, onOpen } = resourceHost();
    render(
      <LinkProvider handler={handler}>
        <Link to={{ resource: GADGET }}>bolt</Link>
      </LinkProvider>,
    );

    fireEvent(
      screen.getByRole('link'),
      new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 1 }),
    );
    expect(onOpen).toHaveBeenCalledWith(GADGET, { ...FACTS, type: 'auxclick', button: 1 });
  });

  it('is its text and no anchor when the host has no page that shows the resource, and when it has no way to open a resource at all', () => {
    const none = resourceHost(() => undefined);
    const { container, rerender } = render(
      <LinkProvider handler={none.handler}>
        <Link to={{ resource: GADGET }}>bolt</Link>
      </LinkProvider>,
    );
    expect(container.querySelector('a')).toBeNull();
    expect(container.textContent).toBe('bolt');

    const bare: LinkHandler = { hrefOf: () => '#', onOpen: () => undefined };
    rerender(
      <LinkProvider handler={bare}>
        <Link to={{ resource: GADGET }}>bolt</Link>
      </LinkProvider>,
    );
    expect(container.querySelector('a')).toBeNull();
    expect(container.textContent).toBe('bolt');
    expect(none.onOpen).not.toHaveBeenCalled();
  });

  it("sends no intent to the host: the page that shows a resource is the host's to find when it is chosen", () => {
    const { handler, onIntent } = resourceHost();
    render(
      <LinkProvider handler={handler}>
        <Link to={{ resource: GADGET }}>bolt</Link>
      </LinkProvider>,
    );

    const link = screen.getByRole('link');
    fireEvent.pointerEnter(link, { pointerId: 1, pointerType: 'mouse', clientX: 10, clientY: 10 });
    fireEvent.pointerMove(link, {
      pointerId: 1,
      pointerType: 'mouse',
      buttons: 0,
      clientX: 11,
      clientY: 10,
      movementX: 1,
    });
    fireEvent.focus(link);
    expect(onIntent).not.toHaveBeenCalled();
  });
});

describe('Link intent', () => {
  type Phase = 'on' | 'off';
  type How = 'pointer' | 'focus';
  const mouseMove = { pointerType: 'mouse', buttons: 0, clientX: 11, clientY: 10, movementX: 1 };
  const intentOf = () => {
    const onIntent = vi.fn<(target: PageLinkTarget, phase: Phase, how: How) => void>();
    const parts = handlerOf();
    const handler: LinkHandler = { ...parts.handler, onIntent };
    return { handler, onIntent };
  };

  function renderIntent(handler: LinkHandler, to: PageLinkTarget = TARGET) {
    const view = render(
      <LinkProvider handler={handler}>
        <Link to={to}>orders-api</Link>
      </LinkProvider>,
    );
    return { ...view, link: screen.getByRole('link', { name: 'orders-api' }) };
  }

  it.each(['mouse', 'pen'])(
    'starts one pointer intent on %s movement, not on entry or a layout move',
    (pointerType) => {
      const { handler, onIntent } = intentOf();
      const { link } = renderIntent(handler);
      const at = { pointerType, buttons: 0, clientX: 10, clientY: 10 };

      // Layout changes can send both entry and a zero-delta move to the row under a stationary pointer.
      fireEvent.pointerEnter(link, at);
      expect(onIntent).not.toHaveBeenCalled();
      fireEvent.pointerMove(link, { ...at, movementX: 0, movementY: 0 });
      expect(onIntent).not.toHaveBeenCalled();

      // Engines can omit movement deltas despite changing client coordinates.
      fireEvent.pointerMove(link, { ...at, clientX: 10.5, movementX: 0, movementY: 0 });
      expect(onIntent.mock.calls).toEqual([[TARGET, 'on', 'pointer']]);
      fireEvent.pointerMove(link, { ...at, clientX: 12, movementX: 1 });
      expect(onIntent.mock.calls).toEqual([[TARGET, 'on', 'pointer']]);

      const away = { ...at, clientX: 13 };
      fireEvent.pointerLeave(link, away);
      fireEvent.pointerEnter(link, away);
      expect(onIntent.mock.calls).toEqual([
        [TARGET, 'on', 'pointer'],
        [TARGET, 'off', 'pointer'],
      ]);

      fireEvent.pointerMove(link, { ...away, clientY: 11, movementY: 1 });
      expect(onIntent.mock.calls).toEqual([
        [TARGET, 'on', 'pointer'],
        [TARGET, 'off', 'pointer'],
        [TARGET, 'on', 'pointer'],
      ]);
    },
  );

  it('says on when the keyboard focuses the link and off when focus leaves it, and says it was the focus', () => {
    const { handler, onIntent } = intentOf();
    const { link } = renderIntent(handler);
    act(() => {
      link.focus();
    });
    expect(onIntent.mock.calls).toEqual([[TARGET, 'on', 'focus']]);
    act(() => {
      link.blur();
    });
    expect(onIntent.mock.calls).toEqual([
      [TARGET, 'on', 'focus'],
      [TARGET, 'off', 'focus'],
    ]);
  });

  it('keeps the pointer and the focus apart: the pointer that leaves says nothing of the focus that stays', () => {
    const { handler, onIntent } = intentOf();
    const { link, unmount } = renderIntent(handler);
    fireEvent.pointerMove(link, mouseMove);
    act(() => {
      link.focus();
    });
    fireEvent.pointerLeave(link, { pointerType: 'mouse' });
    expect(onIntent.mock.calls).toEqual([
      [TARGET, 'on', 'pointer'],
      [TARGET, 'on', 'focus'],
      [TARGET, 'off', 'pointer'],
    ]);
    // What is still on when the link goes away ends then.
    unmount();
    expect(onIntent.mock.calls.at(-1)).toEqual([TARGET, 'off', 'focus']);
    expect(onIntent).toHaveBeenCalledTimes(4);
  });

  it.each([
    { pointerType: 'touch', buttons: 0 },
    { pointerType: 'mouse', buttons: 1 },
    { pointerType: 'mouse', buttons: 2 },
    { pointerType: 'mouse', buttons: 4 },
  ])('ignores $pointerType movement with buttons=$buttons', (pointer) => {
    const { handler, onIntent } = intentOf();
    const { link, unmount } = renderIntent(handler);
    fireEvent.pointerEnter(link, { ...pointer, clientX: 10 });
    fireEvent.pointerMove(link, { ...pointer, clientX: 11, movementX: 1 });
    fireEvent.pointerLeave(link, { ...pointer, clientX: 12 });
    unmount();
    expect(onIntent).not.toHaveBeenCalled();
  });

  it('ends pointer intent on press without blocking the click that opens the link', () => {
    const { handler, onIntent } = intentOf();
    const { onOpen } = handlerOf();
    const { link } = renderIntent({ ...handler, onOpen });

    fireEvent.pointerMove(link, mouseMove);
    expect(fireEvent.pointerDown(link, { pointerType: 'mouse', button: 0, buttons: 1 })).toBe(true);
    expect(onIntent.mock.calls).toEqual([
      [TARGET, 'on', 'pointer'],
      [TARGET, 'off', 'pointer'],
    ]);

    fireEvent.pointerMove(link, { ...mouseMove, buttons: 1, clientX: 12 });
    fireEvent.pointerUp(link, { pointerType: 'mouse', button: 0 });
    expect(fireEvent.click(link, { button: 0 })).toBe(false);
    expect(onOpen.mock.calls).toEqual([[TARGET, FACTS]]);
    expect(onIntent).toHaveBeenCalledTimes(2);
  });

  it('leaves the context menu native and ends only an active pointer intent', () => {
    const { handler, onIntent } = intentOf();
    const { link } = renderIntent(handler);
    act(() => {
      link.focus();
    });

    expect(fireEvent.contextMenu(link, { button: 2 })).toBe(true);
    expect(onIntent.mock.calls).toEqual([[TARGET, 'on', 'focus']]);

    fireEvent.pointerMove(link, mouseMove);
    expect(fireEvent.contextMenu(link, { button: 2 })).toBe(true);
    expect(onIntent.mock.calls).toEqual([
      [TARGET, 'on', 'focus'],
      [TARGET, 'on', 'pointer'],
      [TARGET, 'off', 'pointer'],
    ]);
    fireEvent.pointerLeave(link, { pointerType: 'mouse' });

    act(() => {
      link.blur();
    });
    expect(onIntent).toHaveBeenCalledTimes(4);
    expect(onIntent.mock.calls.at(-1)).toEqual([TARGET, 'off', 'focus']);
  });

  it('is not needed: a handler without it gives a link that still works, and the anchor carries no extra attribute', () => {
    const { handler, onOpen } = handlerOf();
    const { link } = renderIntent(handler);
    fireEvent.pointerMove(link, mouseMove);
    act(() => {
      link.focus();
    });
    fireEvent.click(link, { button: 0 });
    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(link.getAttributeNames().sort()).toEqual(['class', 'data-ov-part', 'href', 'tabindex']);
  });

  describe('a link that goes away with the pointer or the focus on it sends no leave and no blur', () => {
    it('says off for what it said on for, when it unmounts', () => {
      const { handler, onIntent } = intentOf();
      const { link, unmount } = renderIntent(handler);
      fireEvent.pointerMove(link, mouseMove);
      expect(onIntent).toHaveBeenCalledTimes(1);
      unmount();
      expect(onIntent.mock.calls).toEqual([
        [TARGET, 'on', 'pointer'],
        [TARGET, 'off', 'pointer'],
      ]);
    });

    it('says off for the focus too', () => {
      const { handler, onIntent } = intentOf();
      const { link, unmount } = renderIntent(handler);
      act(() => {
        link.focus();
      });
      unmount();
      expect(onIntent.mock.calls).toEqual([
        [TARGET, 'on', 'focus'],
        [TARGET, 'off', 'focus'],
      ]);
    });

    it('says nothing more when it unmounts after it said off', () => {
      const { handler, onIntent } = intentOf();
      const { link, unmount } = renderIntent(handler);
      fireEvent.pointerMove(link, mouseMove);
      fireEvent.pointerLeave(link, { pointerType: 'mouse' });
      act(() => {
        link.focus();
        link.blur();
      });
      unmount();
      expect(onIntent).toHaveBeenCalledTimes(4);
    });

    it('says off when its tab is hidden (`Activity` cleans its effects up and keeps its elements), and nothing more when the tab is shown again', () => {
      const { handler, onIntent } = intentOf();
      const tab = (mode: 'visible' | 'hidden') => (
        <LinkProvider handler={handler}>
          <Activity mode={mode}>
            <Link to={TARGET}>orders-api</Link>
          </Activity>
        </LinkProvider>
      );
      const view = render(tab('visible'));
      fireEvent.pointerMove(
        view.getByRole('link', { name: 'orders-api', hidden: true }),
        mouseMove,
      );
      expect(onIntent).toHaveBeenCalledTimes(1);

      view.rerender(tab('hidden'));
      expect(onIntent.mock.calls).toEqual([
        [TARGET, 'on', 'pointer'],
        [TARGET, 'off', 'pointer'],
      ]);
      view.rerender(tab('visible'));
      expect(onIntent).toHaveBeenCalledTimes(2);
      // The first movement after the tab is shown starts a new intent.
      fireEvent.pointerMove(view.getByRole('link', { name: 'orders-api' }), {
        ...mouseMove,
        clientX: 12,
      });
      expect(onIntent.mock.calls.at(-1)).toEqual([TARGET, 'on', 'pointer']);
    });

    it('says off for the target it said on for when its target changed while the pointer rested on it, as a row of a list does when its content moves', () => {
      const { handler, onIntent } = intentOf();
      const other: PageLinkTarget = { page: 'items', params: { name: 'billing-api' } };
      const view = render(
        <LinkProvider handler={handler}>
          <Link to={TARGET}>orders-api</Link>
        </LinkProvider>,
      );
      fireEvent.pointerMove(view.getByRole('link'), mouseMove);
      view.rerender(
        <LinkProvider handler={handler}>
          <Link to={other}>orders-api</Link>
        </LinkProvider>,
      );
      fireEvent.pointerLeave(view.getByRole('link'), { pointerType: 'mouse' });
      expect(onIntent.mock.calls).toEqual([
        [TARGET, 'on', 'pointer'],
        [TARGET, 'off', 'pointer'],
      ]);
    });

    it('says off to the handler that it said on to, when the provider changed meanwhile', () => {
      const first = intentOf();
      const second = intentOf();
      const view = render(
        <LinkProvider handler={first.handler}>
          <Link to={TARGET}>orders-api</Link>
        </LinkProvider>,
      );
      fireEvent.pointerMove(view.getByRole('link'), mouseMove);
      view.rerender(
        <LinkProvider handler={second.handler}>
          <Link to={TARGET}>orders-api</Link>
        </LinkProvider>,
      );
      view.unmount();
      expect(first.onIntent.mock.calls).toEqual([
        [TARGET, 'on', 'pointer'],
        [TARGET, 'off', 'pointer'],
      ]);
      expect(second.onIntent).not.toHaveBeenCalled();
    });
  });

  it('commits no renders for pointer or focus intent', () => {
    const { handler } = intentOf();
    let commits = 0;
    const view = render(
      <Profiler
        id="link"
        onRender={() => {
          commits += 1;
        }}
      >
        <LinkProvider handler={handler}>
          <Link to={TARGET}>orders-api</Link>
        </LinkProvider>
      </Profiler>,
    );
    const link = view.getByRole('link', { name: 'orders-api' });
    const before = commits;
    fireEvent.pointerMove(link, mouseMove);
    fireEvent.pointerDown(link, { pointerType: 'mouse', button: 0, buttons: 1 });
    fireEvent.pointerUp(link, { pointerType: 'mouse', button: 0 });
    fireEvent.pointerMove(link, { ...mouseMove, clientX: 12 });
    fireEvent.contextMenu(link, { button: 2 });
    fireEvent.pointerLeave(link, { pointerType: 'mouse' });
    act(() => {
      link.focus();
      link.blur();
    });
    expect(commits).toBe(before);
  });
});

describe('Link examples: the a11y matrix', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [exampleName, row] of Object.entries(MATRIX)) {
    const Example = (examples as Record<string, () => ReactElement>)[exampleName];
    it(`${exampleName}: ${row.links.length} link named ${row.links.join(', ')}`, () => {
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      const links = screen.queryAllByRole('link');
      expect(links).toHaveLength(row.links.length);
      for (const name of row.links) {
        const link = screen.getByRole('link', { name });
        // a real anchor with an address, in the tab order with nothing to make it mouse-only
        expect(link.tagName).toBe('A');
        expect(link.getAttribute('href')).toMatch(/^#\//);
        expect(link.tabIndex).toBe(0);
        link.focus();
        expect(document.activeElement).toBe(link);
        expect(link.hasAttribute('data-ov-mono')).toBe(row.mono === true);
      }

      expect(container.textContent?.replace(/\s+/g, ' ').trim()).toBe(row.text);
      expect(screen.queryAllByRole('button')).toHaveLength(0);
      expect(container.querySelector('[title]')).toBeNull();
    });
  }

  it('ReportsItsActivation writes how the destination was asked to open, from the facts of the event', () => {
    const Example = examples.ReportsItsActivation;
    render(<Example />);
    const link = screen.getByRole('link', { name: 'orders-api' });
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('Nothing opened yet.');
    const ways: ReadonlyArray<readonly [Record<string, boolean>, string]> = [
      [{}, 'plain'],
      [{ altKey: true }, 'here'],
      [{ metaKey: true }, 'background'],
      [{ ctrlKey: true }, 'background'],
      [{ metaKey: true, shiftKey: true }, 'new'],
      [{ shiftKey: true }, 'window'],
    ];
    for (const [modifiers, way] of ways) {
      fireEvent.click(link, modifiers);
      expect(status.textContent, way).toBe(`Opened items as ${way}`);
    }

    fireEvent(link, new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 1 }));
    expect(status.textContent).toBe('Opened items as background');
  });

  it('ClippedByNarrowBox: the link holds the name once, whole, and the box is the narrow one', () => {
    const Example = examples.ClippedByNarrowBox;
    const { container } = render(<Example />);
    const link = screen.getByRole('link');
    expect(link.querySelectorAll('[data-ov-clip]')).toHaveLength(1);
    expect(link.parentElement).toBe(container.firstElementChild);
  });
});

// The stylesheet, as the rules it holds: jsdom lays nothing out, so what the stylesheet must say is asserted here and what a browser
// paints from it is measured in WebKit and Chromium against the mock.
const css = await readFile(path.join(import.meta.dirname, 'Link.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the Link stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it("is the mock's link: the link colour, no underline at rest, an underline on hover, the pointer", () => {
    expect(rule('.root')).toEqual({
      color: 'var(--ov-link)',
      'text-decoration': 'none',
      cursor: 'pointer',
    });
    expect(rule('.root:hover')).toEqual({ 'text-decoration': 'underline' });
  });

  it('draws the ring of every control for the keyboard only: 2 px, outside the box by 2 px', () => {
    expect(rule('.root:focus-visible')).toEqual({
      outline: '2px solid var(--ov-focus-ring)',
      'outline-offset': '2px',
    });
    expect(css).not.toMatch(/:focus\s*[{,]/);
  });

  it('sets no type of its own at rest: a link takes the size, weight and line of its sentence, cell or row', () => {
    const root = rule('.root');
    for (const property of ['font-size', 'font-weight', 'line-height', 'font-family']) {
      expect(root, property).not.toHaveProperty(property);
    }
  });

  it("draws the code face of the mock's `.mono`: 13/18, no ligatures, and a heading keeps its own size", () => {
    expect(rule(".root[data-ov-mono='true']")).toMatchObject({
      'font-family': 'var(--ov-font-code)',
      'font-size': 'var(--ov-fs-13)',
      'line-height': 'var(--ov-lh-18)',
      'font-variant-ligatures': 'none',
    });
    for (const heading of ['h1', 'h2', 'h3', 'h4']) {
      expect(rule(`${heading} .root[data-ov-mono='true']`), heading).toEqual({
        'font-size': 'inherit',
        'line-height': 'inherit',
      });
    }
  });

  it("makes the anchor a box of the line's width that holds a clipping child, so a name inside can be cut", () => {
    expect(rule('.root:has(> [data-ov-clip])')).toEqual({
      display: 'inline-block',
      'min-width': '0',
      'max-width': '100%',
      'vertical-align': 'bottom',
    });
  });

  it('never fades a state with opacity, and takes its paint from tokens', () => {
    expect(css).not.toMatch(/opacity\s*:/);
    for (const token of ['--ov-link', '--ov-font-code']) {
      expect(css, token).toContain(`var(${token})`);
    }
  });
});

describe('a link to a linked row', () => {
  const onOpen = vi.fn<(activation: LinkActivation) => void>();
  const handler: LinkHandler = {
    ...handlerOf().handler,
    linked: (handle) =>
      handle === 'h1'
        ? { href: '#/owner/item?name=second', open: onOpen }
        : handle === 'h2'
          ? 'No page shows it.'
          : undefined,
  };
  const row = (handle: string) =>
    render(
      <LinkProvider handler={handler}>
        <Link to={{ linked: handle }}>second</Link>
      </LinkProvider>,
    );

  it('is a native anchor at the address the host gives the row, and opens with what the person did', () => {
    // No test makes a trusted event: the host of this one takes every press for a person's.
    render(
      <LinkProvider handler={{ ...handler, trusts: () => true }}>
        <Link to={{ linked: 'h1' }}>second</Link>
      </LinkProvider>,
    );
    const link = screen.getByRole('link', { name: 'second' });
    expect(link.getAttribute('href')).toBe('#/owner/item?name=second');
    fireEvent.click(link, { metaKey: true });
    expect(onOpen).toHaveBeenCalledWith({ ...FACTS, metaKey: true });
  });

  it("opens for a person's press alone: a script that presses it opens nothing and leaves the page where it is", () => {
    onOpen.mockClear();
    row('h1');
    const link = screen.getByRole<HTMLAnchorElement>('link', { name: 'second' });
    const scripted = [
      new MouseEvent('click', { bubbles: true, cancelable: true }),
      new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 1 }),
    ];
    act(() => {
      link.click();
      for (const event of scripted) {
        link.dispatchEvent(event);
      }
    });
    expect(onOpen).not.toHaveBeenCalled();
    expect(scripted.map((event) => event.defaultPrevented)).toEqual([true, true]);
  });
  it('is its text, with why it opens nothing, where the host opens nothing', () => {
    const { container } = row('h2');
    expect(screen.queryByRole('link')).toBeNull();
    expect(container.textContent).toContain('second');
    expect(
      screen.getByRole('img', { name: 'Link: No page shows it.' }).getAttribute('data-ov-tip'),
    ).toBe('No page shows it.');
  });

  it('keeps the mark outside of what is cut, so that a long name does not take it away', () => {
    row('h2');
    const mark = screen.getByRole('img', { name: 'Link: No page shows it.' });
    expect(mark.previousElementSibling?.textContent).toBe('second');
    expect(mark.previousElementSibling?.hasAttribute('data-ov-clip')).toBe(true);
    expect(mark.closest('[data-ov-clip]')).toBeNull();
  });

  it('is its text alone for a handle the host did not give', () => {
    const { container } = row('invented');
    expect(screen.queryByRole('link')).toBeNull();
    expect(container.textContent).toBe('second');
  });

  it('is its text alone under a host that hands out no rows', () => {
    const { container } = render(
      <LinkProvider handler={handlerOf().handler}>
        <Link to={{ linked: 'h1' }}>second</Link>
      </LinkProvider>,
    );
    expect(screen.queryByRole('link')).toBeNull();
    expect(container.textContent).toBe('second');
  });
});
