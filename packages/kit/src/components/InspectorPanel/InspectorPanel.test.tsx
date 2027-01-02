import { act, fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import type { ReactElement } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { Badge } from '../Badge';
import { VisualSourceProvider, type VisualSource } from '../ResourceGlyph';
import { InspectorPanel, type InspectorPanelProps } from './InspectorPanel';
import * as examples from './InspectorPanel.examples';

const noop = () => undefined;

// jsdom lays nothing out, so what the stylesheet must say is asserted from its rules, and what a browser paints from it is looked at in WebKit and Chromium (the parts page, at both test viewports).
const css = await readFile(path.join(import.meta.dirname, 'InspectorPanel.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('InspectorPanel', () => {
  it('is named by its title, an h2, and draws an icon, a meta line and a status only when it is given them', () => {
    const { container, rerender } = render(<InspectorPanel title="orders-api" onClose={noop} />);
    expect(screen.getByRole('heading', { level: 2, name: 'orders-api' })).toBeDefined();
    expect(container.querySelector('[data-ov-part="icon"]')).toBeNull();
    expect(container.querySelector('[data-ov-part="meta"]')).toBeNull();

    rerender(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        icon="server"
        meta="checkout · north-1"
        status={{ role: 'attention', label: 'Degraded' }}
      />,
    );
    expect(container.querySelector('[data-ov-part="icon"]')?.getAttribute('aria-hidden')).toBe(
      'true',
    );
    const meta = container.querySelector('[data-ov-part="meta"]')!;
    expect(meta.firstElementChild?.getAttribute('data-ov-role')).toBe('attention');
    expect(meta.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('status-warning');
    expect(meta.textContent).toBe('Degradedcheckout · north-1');

    // Work that waits to start is the clock, not the loader.
    rerender(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        status={{ role: 'progress', label: 'Last seen', motion: 'still' }}
      />,
    );
    expect(screen.getByText('Last seen').querySelector('[data-ov-icon-motion]')).toBeNull();
    rerender(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        status={{ role: 'progress', label: 'Pending', queued: true }}
      />,
    );
    expect(
      container.querySelector('[data-ov-part="meta"] svg')?.getAttribute('data-ov-glyph'),
    ).toBe('clock');
  });

  it('holds one mark of the owner’s own in the line under the title, in the place of the status, and draws no such line for a mark that is not there', () => {
    const { container, rerender } = render(
      <InspectorPanel
        title="North"
        onClose={noop}
        stateMark={<Badge icon="dot" tone="success" label="Recording" focusable={false} />}
      />,
    );
    const meta = container.querySelector('[data-ov-part="meta"]')!;
    expect(meta.querySelector('[data-ov-part="badge"]')?.getAttribute('aria-label')).toBe(
      'Recording',
    );
    expect(meta.querySelector('[data-ov-role]')).toBeNull();

    rerender(<InspectorPanel title="North" onClose={noop} stateMark={null} />);
    expect(container.querySelector('[data-ov-part="meta"]')).toBeNull();
    rerender(<InspectorPanel title="North" onClose={noop} stateMark={false} />);
    expect(container.querySelector('[data-ov-part="meta"]')).toBeNull();
  });

  it('draws the thing’s own glyph in the place of the icon: the window’s visual store first, then the reference’s fallback, then the icon, then the generic box', () => {
    const glyph = (container: HTMLElement) =>
      container.querySelector('[data-ov-part="icon"] svg')?.getAttribute('data-ov-glyph');
    const { container, rerender } = render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        icon="clock"
        visual={{ visual: 'res:orders-api', fallback: 'server' }}
      />,
    );
    expect(glyph(container)).toBe('server');
    expect(container.querySelector('[data-ov-part="header"]')?.getAttribute('data-ov-icon')).toBe(
      'true',
    );

    rerender(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        icon="clock"
        visual={{ visual: 'res:orders-api' }}
      />,
    );
    expect(glyph(container)).toBe('clock');

    rerender(<InspectorPanel title="orders-api" onClose={noop} visual={{ type: 'type:orders' }} />);
    expect(glyph(container)).toBe('box');

    const resolved = { icon: 'layers' };
    const store: VisualSource = {
      get: (key) => (key === 'res:orders-api' ? resolved : undefined),
      subscribe: () => () => undefined,
    };
    rerender(
      <VisualSourceProvider source={store}>
        <InspectorPanel
          title="orders-api"
          onClose={noop}
          icon="clock"
          visual={{ visual: 'res:orders-api', fallback: 'server' }}
        />
      </VisualSourceProvider>,
    );
    expect(glyph(container)).toBe('layers');
  });

  it('draws the owner’s own lead in the place of the icon, as decoration, and it wins over the icon and the visual', () => {
    const { container, rerender } = render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        icon="clock"
        visual={{ visual: 'res:orders-api', fallback: 'server' }}
        lead={<img data-testid="mark" alt="" src="/_/plugins/atlas/icon" />}
      />,
    );
    const place = container.querySelector('[data-ov-part="icon"]');
    expect(place?.getAttribute('aria-hidden')).toBe('true');
    expect(within(place as HTMLElement).getByTestId('mark')).toBeDefined();
    expect(container.querySelectorAll('[data-ov-part="icon"]')).toHaveLength(1);
    expect(
      container.querySelector('svg[data-ov-glyph="clock"], svg[data-ov-glyph="server"]'),
    ).toBeNull();
    expect(container.querySelector('[data-ov-part="header"]')?.getAttribute('data-ov-icon')).toBe(
      'true',
    );

    // No lead: the icon is where it was.
    rerender(<InspectorPanel title="orders-api" onClose={noop} icon="clock" />);
    expect(
      container.querySelector('[data-ov-part="icon"] svg')?.getAttribute('data-ov-glyph'),
    ).toBe('clock');
  });

  it('lays the owner’s own parts out in the body under the facts and the notice, and watches them as it watches the facts', () => {
    const watched: Element[] = [];
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe(element: Element) {
          watched.push(element);
        }

        unobserve() {
          /* what is watched here is never taken back */
        }

        disconnect() {
          watched.length = 0;
        }
      },
    );
    const { container } = render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        rows={[{ label: 'Region', value: 'north-1' }]}
        notice={{ message: 'More to know.' }}
      >
        <p data-own="related">Related things</p>
      </InspectorPanel>,
    );
    const body = container.querySelector<HTMLElement>('[data-ov-part="body"]')!;

    expect(body.children).toHaveLength(3);
    expect(body.lastElementChild?.getAttribute('data-own')).toBe('related');
    expect(watched).toContain(body.lastElementChild);
  });

  it('asks to close with Close, the first control and a Tab stop, and never closes itself', () => {
    const onClose = vi.fn();
    render(
      <InspectorPanel
        title="orders-api"
        onClose={onClose}
        primary={{ label: 'Open', onSelect: noop }}
      />,
    );
    const close = screen.getByRole('button', { name: 'Close' });
    expect(screen.getAllByRole('button')[0]).toBe(close);
    expect(close.tabIndex).toBe(0);
    expect(close.getAttribute('aria-disabled')).toBeNull();
    close.focus();
    expect(document.activeElement).toBe(close);

    fireEvent.click(close);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('heading', { name: 'orders-api' })).toBeDefined();
  });

  it('draws no Close control when the owner cannot close it, and the panel is otherwise the same', () => {
    render(
      <InspectorPanel
        title="orders-api"
        icon="server"
        status={{ role: 'healthy', label: 'Recording' }}
        rows={[{ label: 'Region', value: 'north-1' }]}
        primary={{ label: 'Open', onSelect: noop }}
      />,
    );

    expect(screen.queryByRole('button', { name: 'Close' })).toBeNull();
    expect(screen.getAllByRole('button')[0]).toBe(screen.getByRole('button', { name: 'Open' }));
    expect(screen.getByRole('heading', { name: 'orders-api' })).toBeDefined();
    expect(screen.getByText('Recording')).toBeDefined();
  });

  it('leaves Escape to the region that presents it: it neither closes on it nor swallows it', () => {
    const onClose = vi.fn();
    const seen = vi.fn();
    render(
      <div
        onKeyDown={(event) => {
          seen(event.key, event.defaultPrevented);
        }}
      >
        <InspectorPanel title="orders-api" onClose={onClose} />
      </div>,
    );
    fireEvent.keyDown(screen.getByRole('button', { name: 'Close' }), { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();
    expect(seen).toHaveBeenCalledWith('Escape', false);
  });

  it('makes the body a Tab stop, a group named by the title, only while its content overflows it, and watches the body and what is in it', () => {
    const watchers: Array<{
      readonly callback: () => void;
      readonly observed: Element[];
      disconnected: boolean;
    }> = [];
    vi.stubGlobal(
      'ResizeObserver',
      class {
        readonly watcher: (typeof watchers)[number];
        constructor(callback: () => void) {
          this.watcher = { callback, observed: [], disconnected: false };
          watchers.push(this.watcher);
        }

        observe(element: Element) {
          this.watcher.observed.push(element);
        }

        unobserve() {
          /* what is watched here is never taken back */
        }

        disconnect() {
          this.watcher.disconnected = true;
        }
      },
    );
    let tall = false;
    vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(() => (tall ? 400 : 100));
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(200);

    const { container, rerender, unmount } = render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        rows={[{ label: 'Region', value: 'north-1' }]}
        primary={{ label: 'Open', onSelect: noop }}
      />,
    );
    const body = container.querySelector<HTMLElement>('[data-ov-part="body"]')!;
    // A short body has nothing to scroll: no stop, no group.
    expect(screen.queryByRole('group')).toBeNull();
    expect(body.hasAttribute('tabindex')).toBe(false);

    // The body and each thing in it are watched: the region gives the body another height, or the record has more facts.
    const watcher = watchers.at(-1)!;
    expect(watcher.observed).toHaveLength(1 + body.children.length);
    expect(watcher.observed).toContain(body);
    expect(watcher.observed).toContain(body.firstElementChild);

    tall = true;
    act(() => {
      watcher.callback();
    });
    expect(screen.getByRole('group', { name: 'orders-api' })).toBe(body);
    expect(body.tabIndex).toBe(0);
    expect(
      screen.getByRole('button', { name: 'Close' }).compareDocumentPosition(body) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      body.compareDocumentPosition(screen.getByRole('button', { name: 'Open' })) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    tall = false;
    act(() => {
      watcher.callback();
    });
    expect(screen.queryByRole('group')).toBeNull();
    expect(body.hasAttribute('tabindex')).toBe(false);

    // A new record is watched by a new observer, which has its children: the old one is gone.
    rerender(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        rows={[{ label: 'Region', value: 'north-2' }]}
        notice={{ message: 'More to know.' }}
      />,
    );
    expect(watcher.disconnected).toBe(true);
    const renewed = watchers.at(-1)!;
    expect(renewed).not.toBe(watcher);
    expect(renewed.observed).toHaveLength(1 + body.children.length);

    unmount();
    expect(renewed.disconnected).toBe(true);

    // Read before the first paint: a body that overflows when it is first drawn is a stop at once, with no change of size to wait for.
    tall = true;
    render(
      <InspectorPanel
        title="billing-worker"
        onClose={noop}
        rows={[{ label: 'Region', value: 'north-1' }]}
      />,
    );
    expect(screen.getByRole('group', { name: 'billing-worker' }).tabIndex).toBe(0);
  });

  it('lists the facts as a key-value list: text, text in the code face, short texts as chips, and a dash named for what is missing', () => {
    const { container } = render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        rows={[
          { label: 'Region', value: 'north-1' },
          { label: 'Identifier', value: 'i-02048ad7', mono: true },
          { label: 'Labels', value: ['checkout', 'backend'], mono: true },
          { label: 'Owner' },
          { label: 'Groups', value: [] },
        ]}
      />,
    );
    expect([...container.querySelectorAll('dt')].map((term) => term.textContent)).toEqual([
      'Region',
      'Identifier',
      'Labels',
      'Owner',
      'Groups',
    ]);
    const values = [...container.querySelectorAll('dd')];
    expect(values.at(0)?.textContent).toBe('north-1');
    expect(values.at(1)?.firstElementChild?.tagName).toBe('SPAN');
    // A list is chips, one to an item, in a list that says so (a list with no markers is not one to VoiceOver otherwise), and a chip that is cut shows its whole text in a tip. The code face is for text: it is not applied to a list.
    const labels = values.at(2)!;
    expect(labels.firstElementChild?.tagName).toBe('UL');
    expect(labels.firstElementChild?.getAttribute('role')).toBe('list');
    const items = within(labels).getAllByRole('listitem');
    expect(items.map((item) => item.textContent)).toEqual(['checkout', 'backend']);
    expect(items.every((item) => item.firstElementChild?.hasAttribute('data-ov-clip'))).toBe(true);
    expect(screen.getByRole('img', { name: 'No owner' })).toBeDefined();
    expect(screen.getByRole('img', { name: 'No groups' })).toBeDefined();
  });

  it('puts a Copy button, named for its copyLabel, after a text value and hands the value to onCopy; none without onCopy, or for a list or a missing value', () => {
    const onCopy = vi.fn();
    const rows = [
      { label: 'Identifier', value: 'i-02048ad7', mono: true, copyLabel: 'identifier' },
      { label: 'Labels', value: ['checkout'], copyLabel: 'labels' },
      { label: 'Owner', copyLabel: 'owner' },
      { label: 'Region', value: 'north-1' },
    ];
    const { rerender } = render(
      <InspectorPanel title="orders-api" onClose={noop} rows={rows} onCopy={onCopy} />,
    );
    const copy = screen.getByRole('button', { name: 'Copy identifier' });
    expect(copy.getAttribute('data-ov-variant')).toBe('ghost');
    expect(copy.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('copy');
    expect(copy.closest('dd')?.textContent).toBe('i-02048ad7');
    fireEvent.click(copy);
    expect(onCopy).toHaveBeenCalledTimes(1);
    expect(onCopy).toHaveBeenCalledWith('i-02048ad7');
    expect(screen.getAllByRole('button', { name: /^Copy / })).toHaveLength(1);

    rerender(<InspectorPanel title="orders-api" onClose={noop} rows={rows} />);
    expect(screen.queryByRole('button', { name: /^Copy / })).toBeNull();
  });

  it('draws the notice after the facts, in its tone with its title, and nothing without one; it is not a live region', () => {
    const { container, rerender } = render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        rows={[{ label: 'Region', value: 'north-1' }]}
        notice={{
          tone: 'error',
          title: 'Cannot reach it.',
          message: 'The address did not answer.',
        }}
      />,
    );
    const notice = container.querySelector('[data-ov-part="notice"]')!;
    expect(notice.getAttribute('data-ov-tone')).toBe('error');
    expect(notice.textContent).toBe('Cannot reach it. The address did not answer.');
    expect(notice.hasAttribute('role')).toBe(false);
    expect(
      container.querySelector('dl')!.compareDocumentPosition(notice) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(container.querySelector('[data-ov-part="body"]')?.contains(notice)).toBe(true);

    rerender(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        rows={[{ label: 'Region', value: 'north-1' }]}
      />,
    );
    expect(container.querySelector('[data-ov-part="notice"]')).toBeNull();
  });

  it('puts the primary action and then the menu trigger in a footer outside the body, and no footer without either', () => {
    const onSelect = vi.fn();
    const { container, rerender } = render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        primary={{ label: 'Open', onSelect }}
        menu={{ id: 'menu-1', key: 'orders-api' }}
      />,
    );
    const footer = container.querySelector('[data-ov-part="footer"]')!;
    expect(container.querySelector('[data-ov-part="body"]')?.contains(footer)).toBe(false);
    const buttons = within(footer as HTMLElement).getAllByRole('button');
    const primary = buttons.at(0)!;
    const trigger = buttons.at(1)!;
    expect(primary.textContent).toBe('Open');
    expect(primary.getAttribute('data-ov-variant')).toBe('primary');
    fireEvent.click(primary);
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect).toHaveBeenCalledWith();

    // The panel registers no menu: its trigger names the owner's menu and this panel's record, and the window's host opens it.
    expect(trigger.textContent).toBe('More actions');
    expect(trigger.getAttribute('data-ov-menu')).toBe('menu-1');
    expect(trigger.getAttribute('data-ov-menu-key')).toBe('orders-api');
    expect(trigger.getAttribute('data-ov-menu-label')).toBe('Actions for orders-api');
    expect(trigger.getAttribute('aria-haspopup')).toBe('menu');

    rerender(<InspectorPanel title="orders-api" onClose={noop} />);
    expect(container.querySelector('[data-ov-part="footer"]')).toBeNull();
  });

  it('keeps a primary action that cannot run in the Tab order, with its reason, and does nothing when it is pressed', () => {
    const onSelect = vi.fn();
    render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        primary={{ label: 'Open', onSelect, disabledReason: 'Sign in first.' }}
      />,
    );
    const primary = screen.getByRole('button', { name: 'Open', description: 'Sign in first.' });
    expect(primary.getAttribute('aria-disabled')).toBe('true');
    expect(primary.tabIndex).toBe(0);
    fireEvent.click(primary);
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('says at once that the request of the primary action is in flight', () => {
    const { rerender } = render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        primary={{ label: 'Retry', onSelect: noop, busy: true }}
      />,
    );
    expect(screen.getByRole('button', { name: 'Retry' }).getAttribute('aria-busy')).toBe('true');
    rerender(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        primary={{ label: 'Retry', onSelect: noop }}
      />,
    );
    expect(screen.getByRole('button', { name: 'Retry' }).hasAttribute('aria-busy')).toBe(false);
  });

  it('has closed props: data only, no className, no style, no elements', () => {
    // Types only: these are never rendered.
    // @ts-expect-error className is not a prop of a kit part
    const withClass: InspectorPanelProps = { title: 'x', onClose: noop, className: 'x' };
    const element: InspectorPanelProps = {
      title: 'x',
      onClose: noop,
      // @ts-expect-error a value is text or a list of texts, never an element
      rows: [{ label: 'a', value: <b>x</b> }],
    };
    const role: InspectorPanelProps = {
      title: 'x',
      onClose: noop,
      // @ts-expect-error the status role is one of the seven of the design
      status: { role: 'done', label: 'x' },
    };
    // @ts-expect-error a menu names the thing it is for, as the menu of a card does
    const menu: InspectorPanelProps = { title: 'x', onClose: noop, menu: { id: 'menu-1' } };
    expect([withClass, element, role, menu]).toHaveLength(4);
  });

  it('renders every example with its heading and a Close button, and axe finds no violation in it', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('heading', { level: 2 }), name).toHaveLength(1);
      expect(screen.getAllByRole('button', { name: 'Close' }), name).toHaveLength(1);
      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map(
          (violation) =>
            `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
        ),
        name,
      ).toEqual([]);
      unmount();
    }
  });
});

describe('the InspectorPanel stylesheet', () => {
  it('is a column that fills the box it is given, whose header and footer keep their size and whose body is the one scroller', () => {
    expect(rule('.root')).toMatchObject({
      display: 'flex',
      'flex-direction': 'column',
      width: '100%',
      height: '100%',
      'min-width': '0',
      'min-height': '0',
      overflow: 'hidden',
    });
    // The host's region paints the surface (`--ov-surface-content`); a fill of its own would stay solid when the window is translucent.
    expect(rule('.root')['background-color']).toBeUndefined();
    expect(rule('.header').flex).toBe('0 0 auto');
    expect(rule('.footer').flex).toBe('0 0 auto');
    expect(rule('.body')).toMatchObject({ flex: '1 1 auto', 'min-height': '0', overflow: 'auto' });
    expect(rule('.copyable > button')['margin-block']).toBe('calc(-1 * var(--ov-row-pad))');
  });
});

describe('InspectorPanel with a footer of its own', () => {
  it('draws the footer after the body, in the place of the primary command and the menu', () => {
    const { container } = render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        primary={{ label: 'Open', onSelect: noop }}
        footer={<span>Own lane</span>}
      >
        <p>Body</p>
      </InspectorPanel>,
    );
    const lane = container.querySelector('[data-ov-part="footer"]')!;
    expect(lane.textContent).toBe('Own lane');
    expect(screen.queryByRole('button', { name: 'Open' })).toBeNull();
    expect(
      screen.getByText('Body').compareDocumentPosition(lane) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(container.querySelectorAll('[data-ov-part="footer"]')).toHaveLength(1);
  });

  it('keeps the primary command when the owner has no footer to give', () => {
    render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        primary={{ label: 'Open', onSelect: noop }}
        footer={null}
      />,
    );
    expect(screen.getByRole('button', { name: 'Open' })).toBeDefined();
  });
});
