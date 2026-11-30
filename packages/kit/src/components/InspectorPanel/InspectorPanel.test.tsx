import { fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { InspectorPanel, type InspectorPanelProps } from './InspectorPanel';
import * as examples from './InspectorPanel.examples';

const noop = () => undefined;

// jsdom lays nothing out, so what the stylesheet must say is asserted from its rules, and what a browser paints from it is looked at in WebKit and Chromium (the parts page, at both test viewports).
const css = await readFile(path.join(import.meta.dirname, 'InspectorPanel.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('InspectorPanel', () => {
  it('is named by its title, an h2, and draws an icon, a meta line and a status only when it is given them', () => {
    const { container, rerender } = render(<InspectorPanel title="orders-api" onClose={noop} />);
    expect(screen.getByRole('heading', { level: 2, name: 'orders-api' })).toBeDefined();
    expect(container.querySelector('[data-ov-part="icon"]')).toBeNull();
    expect(container.querySelector('[data-ov-part="meta"]')).toBeNull();

    rerender(<InspectorPanel title="orders-api" onClose={noop} icon="server" meta="checkout · north-1" status={{ role: 'attention', label: 'Degraded' }} />);
    expect(container.querySelector('[data-ov-part="icon"]')?.getAttribute('aria-hidden')).toBe('true');
    const meta = container.querySelector('[data-ov-part="meta"]')!;
    expect(meta.firstElementChild?.getAttribute('data-ov-role')).toBe('attention');
    expect(meta.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('status-warning');
    expect(meta.textContent).toBe('Degradedcheckout · north-1');

    // Work that waits to start is the clock, not the loader.
    rerender(<InspectorPanel title="orders-api" onClose={noop} status={{ role: 'progress', label: 'Pending', queued: true }} />);
    expect(container.querySelector('[data-ov-part="meta"] svg')?.getAttribute('data-ov-glyph')).toBe('clock');
  });

  it('asks to close with Close, the first control and a Tab stop, and never closes itself', () => {
    const onClose = vi.fn();
    render(<InspectorPanel title="orders-api" onClose={onClose} primary={{ label: 'Open', onSelect: noop }} />);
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

  it('makes a body that holds something a Tab stop, a region named by the title, between Close and the primary action, so that long facts can be scrolled from the keyboard; an empty body is none', () => {
    const { container, rerender } = render(<InspectorPanel title="orders-api" onClose={noop} rows={[{ label: 'Region', value: 'north-1' }]} primary={{ label: 'Open', onSelect: noop }} />);
    const body = screen.getByRole('region', { name: 'orders-api' });
    expect(body.getAttribute('data-ov-part')).toBe('body');
    expect(body.tabIndex).toBe(0);
    expect(screen.getByRole('button', { name: 'Close' }).compareDocumentPosition(body) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(body.compareDocumentPosition(screen.getByRole('button', { name: 'Open' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    // A notice alone is something; no rows and no notice is nothing.
    rerender(<InspectorPanel title="orders-api" onClose={noop} notice={{ message: 'Nothing to show.' }} />);
    expect(screen.getByRole('region', { name: 'orders-api' }).tabIndex).toBe(0);
    rerender(<InspectorPanel title="orders-api" onClose={noop} rows={[]} />);
    expect(screen.queryByRole('region')).toBeNull();
    expect(container.querySelector('[data-ov-part="body"]')?.hasAttribute('tabindex')).toBe(false);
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
    expect([...container.querySelectorAll('dt')].map((term) => term.textContent)).toEqual(['Region', 'Identifier', 'Labels', 'Owner', 'Groups']);
    const values = [...container.querySelectorAll('dd')];
    expect(values.at(0)?.textContent).toBe('north-1');
    expect(values.at(1)?.firstElementChild?.tagName).toBe('SPAN');
    // A list is chips, one to an item, and the code face is for text: it is not applied to a list.
    const labels = values.at(2)!;
    expect(labels.firstElementChild?.tagName).toBe('UL');
    expect(within(labels).getAllByRole('listitem').map((item) => item.textContent)).toEqual(['checkout', 'backend']);
    expect(screen.getByRole('img', { name: 'No owner' })).toBeDefined();
    expect(screen.getByRole('img', { name: 'No groups' })).toBeDefined();
  });

  it('draws the notice after the facts, in its tone with its title, and nothing without one', () => {
    const { container, rerender } = render(
      <InspectorPanel
        title="orders-api"
        onClose={noop}
        rows={[{ label: 'Region', value: 'north-1' }]}
        notice={{ tone: 'error', title: 'Cannot reach it.', message: 'The address did not answer.' }}
      />,
    );
    const notice = container.querySelector('[data-ov-part="notice"]')!;
    expect(notice.getAttribute('data-ov-tone')).toBe('error');
    expect(notice.textContent).toBe('Cannot reach it. The address did not answer.');
    expect(container.querySelector('dl')!.compareDocumentPosition(notice) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(container.querySelector('[data-ov-part="body"]')?.contains(notice)).toBe(true);

    rerender(<InspectorPanel title="orders-api" onClose={noop} rows={[{ label: 'Region', value: 'north-1' }]} />);
    expect(container.querySelector('[data-ov-part="notice"]')).toBeNull();
  });

  it('puts the primary action and then the menu trigger in a footer outside the body, and no footer without either', () => {
    const onSelect = vi.fn();
    const { container, rerender } = render(<InspectorPanel title="orders-api" onClose={noop} primary={{ label: 'Open', onSelect }} menu={{ id: 'menu-1', key: 'orders-api' }} />);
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
    render(<InspectorPanel title="orders-api" onClose={noop} primary={{ label: 'Open', onSelect, disabledReason: 'Sign in first.' }} />);
    const primary = screen.getByRole('button', { name: 'Open', description: 'Sign in first.' });
    expect(primary.getAttribute('aria-disabled')).toBe('true');
    expect(primary.tabIndex).toBe(0);
    fireEvent.click(primary);
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('has closed props: data only, no className, no style, no elements', () => {
    // Types only: these are never rendered.
    // @ts-expect-error className is not a prop of a kit part
    const withClass: InspectorPanelProps = { title: 'x', onClose: noop, className: 'x' };
    // @ts-expect-error a value is text or a list of texts, never an element
    const element: InspectorPanelProps = { title: 'x', onClose: noop, rows: [{ label: 'a', value: <b>x</b> }] };
    // @ts-expect-error the status role is one of the seven of the design
    const role: InspectorPanelProps = { title: 'x', onClose: noop, status: { role: 'done', label: 'x' } };
    expect([withClass, element, role]).toHaveLength(3);
  });

  it('renders every example with its heading and a Close button, and axe finds no violation in it', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('heading', { level: 2 }), name).toHaveLength(1);
      expect(screen.getAllByRole('button', { name: 'Close' }), name).toHaveLength(1);
      const result = await axe.run(container, { rules: { 'color-contrast': { enabled: false }, region: { enabled: false } } });
      expect(result.violations.map((violation) => `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`), name).toEqual([]);
      unmount();
    }
  });
});

describe('the InspectorPanel stylesheet', () => {
  it('is a column that fills the box it is given, whose header and footer keep their size and whose body is the one scroller', () => {
    expect(rule('.root')).toMatchObject({ display: 'flex', 'flex-direction': 'column', width: '100%', height: '100%', 'min-width': '0', 'min-height': '0', overflow: 'hidden', 'background-color': 'var(--ov-bg-island)' });
    expect(rule('.header').flex).toBe('0 0 auto');
    expect(rule('.footer').flex).toBe('0 0 auto');
    expect(rule('.body')).toMatchObject({ flex: '1 1 auto', 'min-height': '0', overflow: 'auto' });
  });

  it('sits in the components layer, and only there', () => {
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });
});
