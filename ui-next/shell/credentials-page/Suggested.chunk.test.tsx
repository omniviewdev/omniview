import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, expect, it, vi } from 'vitest';
import type { HostConnections } from '../../plugins/host/connections';
import type { HostPageProps } from '../../plugins/host/hostPages';
import type { TabsStore } from '../../shell';
import { installPopover, teardown } from '../notices/testing';
import { createCredentialsPage } from './CredentialsPage';
import { createTwin, fakeConnections, filled, FILLED_CONNECTIONS } from './testing';

// The suggestions are a part of the page that is loaded when a slot is first shown. Where it cannot be loaded, it says so in its place and the rest of the page works.

vi.mock('./Suggested', () => {
  throw new Error('the part cannot be loaded');
});

beforeAll(() => {
  installPopover();
  // jsdom has no `showModal` or `close`, which a sheet uses.
  const proto = HTMLDialogElement.prototype as unknown as {
    showModal?: () => void;
    close?: () => void;
  };
  proto.showModal ??= function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };

  proto.close ??= function close(this: HTMLDialogElement) {
    this.removeAttribute('open');
  };
});
afterAll(teardown);
afterEach(cleanup);

function tabsStore(): TabsStore {
  let pageState: unknown;
  const listeners = new Set<() => void>();
  return {
    getSnapshot: () => ({}),
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    selectors: { tab: () => ({ pageState }) },
    setPageState: (_tab: string, value: unknown) => {
      pageState = value;
      for (const listener of listeners) {
        listener();
      }

      return true;
    },
  } as unknown as TabsStore;
}

async function settled(): Promise<void> {
  await act(async () => {
    await vi.dynamicImportSettled();
    for (let turn = 0; turn < 200; turn += 1) {
      await Promise.resolve();
    }
  });
}

it('says that the suggestions could not be loaded, and the slot is chosen for as it always was', async () => {
  const connections = fakeConnections(FILLED_CONNECTIONS);
  // The first slot, whose detail is shown as the connections open, has nothing bound to it.
  const world = filled(Date.now());
  const page = createCredentialsPage({
    client: createTwin({ ...world, bindings: { ...world.bindings, borealis: [] } }).client,
  });
  const plugins = {
    getSnapshot: () => NONE,
    subscribe: () => () => undefined,
  } as unknown as HostPageProps['plugins'];
  render(
    <page.Page
      tabs={tabsStore()}
      tabId="t1"
      plugins={plugins}
      onRetry={vi.fn()}
      openPlugin={vi.fn()}
      connections={{ store: connections.source } as unknown as HostConnections}
    />,
  );
  await settled();
  fireEvent.click(screen.getByRole('button', { name: 'Connections' }));
  // While the part is being loaded its place says so, in words.
  expect(screen.getByText('Reading suggestions…')).toBeInTheDocument();
  await settled();
  const detail = screen.getByRole('complementary', { name: 'Slot details' });
  expect(
    within(detail).getByText("Couldn't load suggestions. Reload Omniview."),
  ).toBeInTheDocument();
  fireEvent.click(within(detail).getByRole('button', { name: 'Choose\u2026' }));
  await settled();
  expect(screen.getByRole('dialog', { name: 'Bind credential' })).toBeInTheDocument();
});

const NONE: readonly never[] = [];
