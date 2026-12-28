// @vitest-environment jsdom
import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  ColumnLayoutsContext,
  createColumnLayouts,
  FIRST_READ_MS,
  SAVE_DELAY_MS,
  type ColumnLayouts,
} from '../../../page/columnLayout';
import { createHostDocument } from '../../../shell/settings/hostDocument';
import { LAYOUT_DOCUMENT } from '../../../shell/settings/layoutReset';
import type { PageWithLayouts } from '../../../page/columnLayout/pageLayouts';
import { memoryLayoutHost, type MemoryLayoutHost } from './testing';
import { usePageLayout } from '../../../page/columnLayout/usePageLayout';

const PAGE: PageWithLayouts = {
  page: 'host/widgets',
  title: 'Widgets',
  layouts: [
    { id: 'cards', label: 'Cards', icon: 'layout-grid' },
    { id: 'table', label: 'Table', icon: 'columns' },
  ],
};

const stored = (pages: Record<string, unknown>) => ({
  version: 1,
  revision: 0,
  lists: { 'acme/list': { columns: [{ id: 'name' }] } },
  details: { 'acme/page': { tabs: [{ id: 'logs' }] } },
  chrome: {},
  pages,
});

function windowOn(host: MemoryLayoutHost): ColumnLayouts {
  const layouts = createColumnLayouts({
    backend: createHostDocument(host.client(), LAYOUT_DOCUMENT),
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  layouts.activate();
  return layouts;
}

const settle = async (ms = 0) => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
};

let choose: (id: string) => void = () => undefined;

function Probe({ name }: { readonly name: string }) {
  const page = usePageLayout(PAGE);
  choose = page.choose;
  return <p data-testid={name}>{page.layout ?? 'not drawn'}</p>;
}

const draw = (layouts: ColumnLayouts | undefined, name = 'one') =>
  render(
    <ColumnLayoutsContext.Provider value={layouts}>
      <Probe name={name} />
    </ColumnLayoutsContext.Provider>,
  );

const shown = (name = 'one') => screen.getByTestId(name).textContent;

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("a page's layout", () => {
  it("is the first of its layouts until one is chosen, and the choice of one window is the other's", async () => {
    const host = memoryLayoutHost(stored({}));
    const one = windowOn(host);
    const two = windowOn(host);
    await settle();
    draw(one);
    draw(two, 'two');
    expect([shown(), shown('two')]).toEqual(['cards', 'cards']);
    act(() => {
      one.pages.write(PAGE.page, 'table');
    });
    await settle(SAVE_DELAY_MS);
    expect([shown(), shown('two')]).toEqual(['table', 'table']);
    expect(host.document()).toMatchObject({ pages: { 'host/widgets': { layout: 'table' } } });
  });

  it('writes its own member and keeps the lists, the detail pages and what it does not know', async () => {
    const host = memoryLayoutHost(stored({ 'acme/other': { layout: 'graph', later: true } }));
    draw(windowOn(host));
    await settle();
    act(() => {
      choose('table');
    });
    await settle(SAVE_DELAY_MS);
    expect(host.document()).toEqual({
      ...stored({
        'acme/other': { layout: 'graph', later: true },
        'host/widgets': { layout: 'table' },
      }),
      revision: 1,
    });
  });

  it('shows the default for a layout this build does not know, and leaves what is stored', async () => {
    const host = memoryLayoutHost(stored({ 'host/widgets': { layout: 'timeline' } }));
    draw(windowOn(host));
    await settle(SAVE_DELAY_MS);
    expect(shown()).toBe('cards');
    expect(host.attempts()).toBe(0);
  });

  it('draws no layout while the first read is out, however long, so that the other one never flashes', async () => {
    const host = memoryLayoutHost(stored({ 'host/widgets': { layout: 'table' } }));
    const client = host.client();
    let answer: () => void = () => undefined;
    const late = new Promise<void>((resolve) => {
      answer = resolve;
    });
    const layouts = createColumnLayouts({
      backend: createHostDocument(
        { ...client, snapshot: async () => late.then(async () => client.snapshot()) },
        LAYOUT_DOCUMENT,
      ),
      lifecycle: { onHide: () => () => undefined },
      report: vi.fn(),
    });
    layouts.activate();
    draw(layouts);
    await settle(FIRST_READ_MS * 20);
    expect(shown()).toBe('not drawn');
    answer();
    await settle();
    expect(shown()).toBe('table');
  });

  it('draws the default when the host cannot be asked, and takes a choice for as long as the page is drawn', async () => {
    const host = memoryLayoutHost(stored({ 'host/widgets': { layout: 'table' } }));
    host.fail(10);
    draw(windowOn(host));
    await settle();
    expect(shown()).toBe('cards');
    act(() => {
      choose('table');
    });
    expect(shown()).toBe('table');
  });

  it('keeps a choice in this window when it cannot be saved', async () => {
    const host = memoryLayoutHost(stored({}));
    const layouts = windowOn(host);
    await settle();
    draw(layouts);
    host.fail(10);
    act(() => {
      choose('table');
    });
    await settle(SAVE_DELAY_MS);
    draw(layouts, 'two');
    expect([shown(), shown('two')]).toEqual(['table', 'table']);
    expect(host.commits).toEqual([]);
  });

  it('takes a choice in a window with nothing to keep it in', () => {
    draw(undefined);
    expect(shown()).toBe('cards');
    act(() => {
      choose('table');
    });
    expect(shown()).toBe('table');
  });
});
