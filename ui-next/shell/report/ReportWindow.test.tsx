import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Draft, ItemView, Launch, LaunchClient, Preview, ReportClient } from './types';
import ReportWindow from './window';

afterEach(cleanup);

// jsdom has no modal dialog: a stand-in opens the element as the attribute does, as the kit's own tests do (`packages/kit/src/components/Sheet/Sheet.test.tsx`).
const dialogPrototype = HTMLDialogElement.prototype as unknown as { showModal?: () => void; close?: () => void };
dialogPrototype.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

dialogPrototype.close ??= function close(this: HTMLDialogElement) {
  this.removeAttribute('open');
};

const item = (id: string, title: string, size: number, extra: Partial<ItemView> = {}): ItemView => ({ id, title, size, records: 0, replaced: 0, on: true, empty: false, note: '', files: [], ...extra });

function draft(over: Partial<Draft> = {}): Draft {
  const items = [item('system', 'App, OS and machine', 2048), item('logs', 'Logs', 10240, { records: 12, replaced: 3 }), item('crashes', 'Recent crash reports', 0, { on: false, empty: true, note: 'no crash reports' })];
  return { reportId: 'ovb_1', category: 'bug', plugin: '', items, totalBytes: 12288, replaced: 3, hideMore: [], plugins: [{ id: 'demo', name: 'Demo', version: '1.0.0' }], crashes: [], crashId: '', destination: 'github.com/omniviewdev/omniview', ...over };
}

const logsPreview: Preview = {
  item: 'logs',
  note: '',
  files: [{ name: 'logs/host.jsonl', kind: 'table', columns: ['Time', 'Level', 'Message', 'Fields'], rows: [['10:00:00.000', 'error', 'failed in <home>/x for <user>', '']], tree: [], text: '', total: 40, truncated: true }],
};

function fakes(launch: Partial<Launch> = {}) {
  let listener: ((launch: Launch) => void) | undefined;
  const client = {
    begin: vi.fn(async () => draft()),
    rebuild: vi.fn(async (request: { hideMore: readonly string[]; category: string }) => draft({ hideMore: request.hideMore, category: request.category })),
    setItem: vi.fn(async (id: string, on: boolean) => draft({ items: draft().items.map((candidate) => (candidate.id === id ? { ...candidate, on } : candidate)) })),
    preview: vi.fn(async () => logsPreview),
    saveBundle: vi.fn(async () => ({ saved: true, path: '/tmp/b.zip', bytes: 4096 })),
    openIssue: vi.fn(async () => ({ url: 'https://github.com/x', destination: 'github.com/omniviewdev/omniview', prefilled: true, bodyBytes: 100, urlBytes: 200, truncated: false, opened: true, body: '' })),
    discard: vi.fn(async () => undefined),
  } satisfies ReportClient;
  const launches: LaunchClient = {
    current: async () => ({ requestId: 1, category: 'bug', plugin: '', crashId: '', ...launch }),
    onLaunch: (next) => {
      listener = next;
      return () => {
        listener = undefined;
      };
    },
  };
  return { client, launches, launch: (next: Launch) => {
    listener?.(next); 
  } };
}

async function mount(launch: Partial<Launch> = {}) {
  const harness = fakes(launch);
  render(<ReportWindow client={harness.client} launches={harness.launches} />);
  await screen.findByText('Logs');
  return harness;
}

describe('Report a problem window', () => {
  it('collects the draft for the launch and lists each item with its size, a Preview and a switch', async () => {
    const { client } = await mount({ category: 'plugin', plugin: 'demo' });
    expect(client.begin).toHaveBeenCalledWith({ category: 'plugin', plugin: 'demo', crashId: '' });
    const row = document.querySelector<HTMLElement>('[data-item="logs"]')!;
    expect(within(row).getByText('10.0 KiB')).toBeInTheDocument();
    expect(within(row).getByRole('button', { name: /Preview/ })).toBeInTheDocument();
    expect(within(row).getByRole('switch', { name: 'Include Logs' })).toBeChecked();
    expect(screen.getByRole('radio', { name: 'Plugin problem' })).toBeChecked();
    expect(screen.getByText('12.0 KiB, 3 replaced')).toBeInTheDocument();
  });

  it('switches an item through the host, and does not offer to switch on an item with nothing in it', async () => {
    const { client } = await mount();
    await userEvent.click(screen.getByRole('switch', { name: 'Include Logs' }));
    expect(client.setItem).toHaveBeenCalledWith('logs', false);
    expect(screen.getByRole('switch', { name: 'Include Recent crash reports' })).toHaveAttribute('aria-disabled', 'true');
  });

  it('previews a table with the replacement markers highlighted and says how much is shown', async () => {
    await mount();
    await userEvent.click(within(document.querySelector<HTMLElement>('[data-item="logs"]')!).getByRole('button', { name: 'Preview' }));
    const dialog = await screen.findByRole('dialog');
    const marks = [...dialog.querySelectorAll('mark')].map((mark) => mark.textContent);
    expect(marks).toEqual(['<home>', '<user>']);
    expect(within(dialog).getByText(/Showing the first 1 of 40 records/)).toBeInTheDocument();
  });

  it('hides more text by collecting again with the text, and lets it be shown again', async () => {
    const { client } = await mount();
    await userEvent.type(screen.getByRole('textbox', { name: 'Text to hide' }), 'Acme');
    await userEvent.click(screen.getByRole('button', { name: 'Hide' }));
    expect(client.rebuild).toHaveBeenLastCalledWith(expect.objectContaining({ hideMore: ['Acme'] }));
    await userEvent.click(await screen.findByRole('button', { name: 'Show again' }));
    expect(client.rebuild).toHaveBeenLastCalledWith(expect.objectContaining({ hideMore: [] }));
  });

  it('collects again when the category changes', async () => {
    const { client } = await mount();
    await userEvent.click(screen.getByRole('radio', { name: 'Slow' }));
    expect(client.rebuild).toHaveBeenLastCalledWith(expect.objectContaining({ category: 'slow' }));
  });

  it('needs a description before it opens an issue or saves, then does both with the form', async () => {
    const { client } = await mount();
    const issue = screen.getByRole('button', { name: /Open a GitHub issue/ });
    expect(issue).toHaveAttribute('aria-disabled', 'true');
    await userEvent.type(screen.getByRole('textbox', { name: /Description/ }), 'it broke');
    await userEvent.type(screen.getByRole('textbox', { name: 'Title' }), 'Broken');
    await userEvent.click(issue);
    expect(client.openIssue).toHaveBeenCalledWith(expect.objectContaining({ title: 'Broken', description: 'it broke', category: 'bug' }));
    await userEvent.click(screen.getByRole('button', { name: /Save bundle/ }));
    expect(client.saveBundle).toHaveBeenCalledTimes(1);
    expect(await screen.findByText(/Saved 4.0 KiB to \/tmp\/b.zip/)).toBeInTheDocument();
  });

  it('has no private upload: the only ways out are the issue and the saved file', async () => {
    await mount();
    expect(screen.queryByText(/privately/i)).toBeNull();
    expect(screen.queryByRole('button', { name: /send/i })).toBeNull();
    expect(screen.queryByRole('textbox', { name: /e-?mail/i })).toBeNull();
  });

  it('starts again for a new launch and keeps what was typed', async () => {
    const harness = await mount();
    await userEvent.type(screen.getByRole('textbox', { name: /Description/ }), 'typed');
    await act(async () => {
      harness.launch({ requestId: 2, category: 'slow', plugin: '', crashId: '' });
    });
    expect(harness.client.begin).toHaveBeenLastCalledWith({ category: 'slow', plugin: '', crashId: '' });
    expect(screen.getByRole('textbox', { name: /Description/ })).toHaveValue('typed');
    expect(screen.getByRole('radio', { name: 'Slow' })).toBeChecked();
  });
});
