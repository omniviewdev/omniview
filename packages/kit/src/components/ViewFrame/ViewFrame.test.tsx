import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { TabPanel, Tabs } from '../Tabs';
import { ViewFrame } from './ViewFrame';

describe('ViewFrame', () => {
  it('keeps the header outside the one scroll region and the content inside it', () => {
    render(
      <ViewFrame label="Settings" header={<h1>Title</h1>}>
        <p>Body</p>
      </ViewFrame>,
    );
    const body = screen.getByRole('region', { name: 'Settings' });
    expect(body.contains(screen.getByText('Body'))).toBe(true);
    expect(body.contains(screen.getByRole('heading', { name: 'Title' }))).toBe(false);
    expect(body.getAttribute('tabindex')).toBe('0');
    // A keyboard-scrollable region that draws no ring (base.css, the scroll-region contract).
    expect(body.hasAttribute('data-ov-scroll-region')).toBe(true);
  });

  it('keeps the strip outside the scroll region and leaves the tab stop to the panel', () => {
    render(
      <ViewFrame
        label="Sections"
        header={<h1>Title</h1>}
        tabs={
          <Tabs
            id="t"
            label="Sections"
            tabs={[{ id: 'a', label: 'A' }]}
            selected="a"
            onSelect={() => undefined}
          />
        }
      >
        <TabPanel id="t" selected="a">
          Panel
        </TabPanel>
      </ViewFrame>,
    );
    const panel = screen.getByRole('tabpanel');
    const body = panel.parentElement;
    expect(body?.getAttribute('data-ov-part')).toBe('view-frame-body');
    expect(body?.contains(screen.getByRole('tablist'))).toBe(false);
    expect(body?.hasAttribute('tabindex')).toBe(false);
    expect(body?.getAttribute('role')).toBe('region');
  });

  it("tells its stylesheet that a strip stands under the header, so the strip's own air is the gap between them", () => {
    const strip = (
      <Tabs
        id="t"
        label="Sections"
        tabs={[{ id: 'a', label: 'A' }]}
        selected="a"
        onSelect={() => undefined}
      />
    );
    const { container, rerender } = render(
      <ViewFrame label="Sections" header={<h1>Title</h1>} tabs={strip}>
        x
      </ViewFrame>,
    );
    const chrome = container.querySelector('[data-ov-part="view-frame-chrome"]');
    expect(chrome?.hasAttribute('data-ov-tabs')).toBe(true);

    rerender(
      <ViewFrame label="Sections" header={<h1>Title</h1>}>
        x
      </ViewFrame>,
    );
    expect(
      container.querySelector('[data-ov-part="view-frame-chrome"]')?.hasAttribute('data-ov-tabs'),
    ).toBe(false);
  });

  it('marks a body that owns its scrolling and does not make it a stop of its own', () => {
    render(
      <ViewFrame label="Items" fill>
        <p>Table</p>
      </ViewFrame>,
    );
    const body = screen.getByRole('region', { name: 'Items' });
    expect(body.hasAttribute('data-ov-fill')).toBe(true);
    expect(body?.hasAttribute('tabindex')).toBe(false);
  });

  it('passes data-* through and draws no chrome rows that were not given', () => {
    const { container } = render(
      <ViewFrame label="Items" data-testid="frame">
        x
      </ViewFrame>,
    );
    expect(screen.getByTestId('frame')).toBe(container.firstElementChild);
    expect(container.querySelector('[data-ov-part="view-frame-chrome"]')).toBeNull();
    expect(container.querySelector('[data-ov-part="view-frame-header"]')).toBeNull();
    expect(container.querySelector('[data-ov-part="view-frame-tabs"]')).toBeNull();
  });

  it('leaves the region where it is while the reset key does not change', () => {
    const { rerender } = render(
      <ViewFrame label="Items" resetKey="a">
        x
      </ViewFrame>,
    );
    const body = screen.getByRole('region', { name: 'Items' });
    body.scrollTop = 40;
    rerender(
      <ViewFrame label="Items" resetKey="a">
        y
      </ViewFrame>,
    );
    expect(body.scrollTop).toBe(40);
  });

  it('names the body by its view, so that a host keeps an offset for each view', () => {
    render(
      <ViewFrame label="Items" resetKey="events">
        x
      </ViewFrame>,
    );
    expect(screen.getByRole('region', { name: 'Items' }).getAttribute('data-ov-view')).toBe(
      'events',
    );
  });
});

describe('ViewFrame offsets', () => {
  it('reopens a view where it was left, and opens a view it has not shown at its start', () => {
    const { rerender } = render(
      <ViewFrame label="Items" resetKey="a">
        x
      </ViewFrame>,
    );
    const body = screen.getByRole('region', { name: 'Items' });
    body.scrollTop = 120;
    fireEvent.scroll(body);
    rerender(
      <ViewFrame label="Items" resetKey="b">
        y
      </ViewFrame>,
    );
    expect(body.scrollTop).toBe(0);
    body.scrollTop = 30;
    fireEvent.scroll(body);
    rerender(
      <ViewFrame label="Items" resetKey="a">
        x
      </ViewFrame>,
    );
    expect(body.scrollTop).toBe(120);
    rerender(
      <ViewFrame label="Items" resetKey="b">
        y
      </ViewFrame>,
    );
    expect(body.scrollTop).toBe(30);
  });
});

describe('ViewFrame content that arrives late', () => {
  type Callback = () => void;
  const callbacks: Callback[] = [];

  afterEach(() => {
    callbacks.length = 0;
    vi.unstubAllGlobals();
  });

  it('ignores the scroll event of a body with nothing to scroll, and puts the offset back once the content can reach it', () => {
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: Callback) {
          callbacks.push(callback);
        }

        observe() {
          /* the callback is driven by the test */
        }
        unobserve() {
          /* what is watched here is never taken back */
        }
        disconnect() {
          /* unused */
        }
      },
    );
    const { rerender } = render(
      <ViewFrame label="Items" resetKey="a">
        x
      </ViewFrame>,
    );
    const body = screen.getByRole('region', { name: 'Items' });
    let content = 1000;
    let top = 0;
    Object.defineProperties(body, {
      clientHeight: { configurable: true, get: () => 100 },
      scrollHeight: { configurable: true, get: () => content },
      scrollTop: {
        configurable: true,
        get: () => top,
        set: (value: number) => {
          top = Math.max(0, Math.min(value, content - 100));
        },
      },
    });
    body.scrollTop = 120;
    fireEvent.scroll(body);
    rerender(
      <ViewFrame label="Items" resetKey="b">
        y
      </ViewFrame>,
    );
    // Back to a, whose content has not arrived: a body with nothing to scroll reports the start, and that is not where a was left.
    content = 100;
    rerender(
      <ViewFrame label="Items" resetKey="a">
        x
      </ViewFrame>,
    );
    fireEvent.scroll(body);
    expect(top).toBe(0);
    content = 1000;
    act(() => {
      for (const callback of callbacks) {
        callback();
      }
    });
    expect(top).toBe(120);
  });
});

describe('ViewFrame edge', () => {
  type Callback = (entries: Array<{ isIntersecting: boolean }>) => void;
  const watched: Array<{
    callback: Callback;
    root: Element | null | undefined;
    target: Element | undefined;
    disconnected: boolean;
  }> = [];

  function install() {
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        readonly record: (typeof watched)[number];
        constructor(callback: Callback, options?: IntersectionObserverInit) {
          this.record = {
            callback,
            root: options?.root as Element | null | undefined,
            target: undefined,
            disconnected: false,
          };
          watched.push(this.record);
        }

        observe(target: Element) {
          this.record.target = target;
        }

        unobserve() {
          /* what is watched here is never taken back */
        }

        disconnect() {
          this.record.disconnected = true;
        }
      },
    );
  }

  afterEach(() => {
    watched.length = 0;
    vi.unstubAllGlobals();
  });

  it("draws the edge under the chrome only while the body is scrolled, watching a sentinel at the body's start", () => {
    install();
    const { container } = render(
      <ViewFrame label="Items" header={<h1>Title</h1>}>
        x
      </ViewFrame>,
    );
    const chrome = container.querySelector('[data-ov-part="view-frame-chrome"]');
    const body = screen.getByRole('region', { name: 'Items' });
    const [watch] = watched;
    expect(watch?.root).toBe(body);
    expect(watch?.target?.parentElement).toBe(body);
    expect(chrome?.hasAttribute('data-ov-scrolled')).toBe(false);
    act(() => {
      watch?.callback([{ isIntersecting: false }]);
    });
    expect(chrome?.hasAttribute('data-ov-scrolled')).toBe(true);
    act(() => {
      watch?.callback([{ isIntersecting: true }]);
    });
    expect(chrome?.hasAttribute('data-ov-scrolled')).toBe(false);
  });

  it('watches the body once the chrome arrives after the first render', () => {
    install();
    const { rerender } = render(<ViewFrame label="Items">x</ViewFrame>);
    expect(watched).toHaveLength(0);
    rerender(
      <ViewFrame label="Items" header={<h1>Title</h1>}>
        x
      </ViewFrame>,
    );
    expect(watched).toHaveLength(1);
  });

  it('watches nothing in a body that does not scroll, and lets go of the sentinel when it unmounts', () => {
    install();
    const filled = render(
      <ViewFrame label="Items" header={<h1>Title</h1>} fill>
        x
      </ViewFrame>,
    );
    expect(watched).toHaveLength(0);
    filled.unmount();
    const scrolling = render(
      <ViewFrame label="Items" header={<h1>Title</h1>}>
        x
      </ViewFrame>,
    );
    scrolling.unmount();
    expect(watched[0]?.disconnected).toBe(true);
  });
});
