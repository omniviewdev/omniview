import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ImageCodec, Picture } from './images/codec';
import type {
  CaptureClient,
  CaptureStatus,
  Draft,
  Form,
  ItemView,
  Launch,
  LaunchClient,
  Preview,
  ReportClient,
  Support,
} from './types';
import ReportWindow from './window';

afterEach(cleanup);

// jsdom has no modal dialog: a stand-in opens the element as the attribute does, as the kit's own tests do (`packages/kit/src/components/Sheet/Sheet.test.tsx`).
const dialogPrototype = HTMLDialogElement.prototype as unknown as {
  showModal?: () => void;
  close?: () => void;
};
dialogPrototype.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

dialogPrototype.close ??= function close(this: HTMLDialogElement) {
  this.removeAttribute('open');
};

const item = (
  id: string,
  title: string,
  size: number,
  extra: Partial<ItemView> = {},
): ItemView => ({
  id,
  title,
  size,
  records: 0,
  replaced: 0,
  on: true,
  empty: false,
  note: '',
  files: [],
  ...extra,
});

function draft(over: Partial<Draft> = {}): Draft {
  const items = [
    item('system', 'App, OS and machine', 2048),
    item('logs', 'Logs', 10240, { records: 12, replaced: 3 }),
    item('crashes', 'Recent crash reports', 0, {
      on: false,
      empty: true,
      note: 'no crash reports',
    }),
  ];
  return {
    reportId: 'ovb_1',
    category: 'bug',
    plugin: '',
    items,
    totalBytes: 12288,
    replaced: 3,
    hideMore: [],
    plugins: [{ id: 'demo', name: 'Demo', version: '1.0.0' }],
    crashes: [],
    crashId: '',
    unavailable: '',
    environment: 'Omniview 1.2.3 (abc123), feature-ui-next, darwin arm64',
    ...over,
  };
}

const logsPreview: Preview = {
  item: 'logs',
  note: '',
  namesMayBeLeft: false,
  files: [
    {
      name: 'logs/host.jsonl',
      kind: 'table',
      columns: ['Time', 'Level', 'Message', 'Fields'],
      rows: [['10:00:00.000', 'error', 'failed in <home>/x for <user>', '']],
      tree: [],
      text: '',
    },
  ],
};

const captureStatus = (over: Partial<CaptureStatus> = {}): CaptureStatus => ({
  state: 'done',
  mode: 'retro',
  pluginId: '',
  windowSeconds: 0,
  endsAt: '',
  notes: [],
  ...over,
});

function fakeCapture() {
  const client = {
    retro: vi.fn(async () => captureStatus()),
    start: vi.fn(async (plugin: string) =>
      captureStatus({ state: 'recording', mode: 'record', pluginId: plugin, windowSeconds: 10 }),
    ),
    stop: vi.fn(async () => captureStatus({ mode: 'record', windowSeconds: 10 })),
    status: vi.fn(async () =>
      captureStatus({ state: 'recording', mode: 'record', windowSeconds: 10 }),
    ),
  } satisfies CaptureClient;
  return client;
}

let pictureId = 0;
const picture = (bytes = 1000): Picture => {
  pictureId += 1;
  return {
    id: pictureId,
    mediaType: 'image/png',
    width: 10,
    height: 8,
    bytes,
    dataUrl: 'data:image/png;base64,AAAA',
  };
};

function fakeCodec(bytes = 1000) {
  return {
    ingest: vi.fn(async () => picture(bytes)),
    load: vi.fn(async () => document.createElement('canvas')),
    encode: vi.fn(async () => picture(bytes)),
    shrink: vi.fn(async (p: Picture) => ({ ...picture(500), mediaType: p.mediaType })),
  } satisfies ImageCodec;
}

function fakes(launch: Partial<Launch> = {}) {
  let listener: ((launch: Launch) => void) | undefined;
  const client = {
    begin: vi.fn(async () => draft()),
    rebuild: vi.fn(async (request: { hideMore: readonly string[]; category: string }) =>
      draft({ hideMore: request.hideMore, category: request.category }),
    ),
    setItem: vi.fn(async (id: string, on: boolean) =>
      draft({
        items: draft().items.map((candidate) =>
          candidate.id === id ? { ...candidate, on } : candidate,
        ),
      }),
    ),
    preview: vi.fn(async () => logsPreview),
    saveBundle: vi.fn(async () => ({ saved: true, path: '/tmp/b.zip', bytes: 4096 })),
    prepare: vi.fn(async (form: Form, extra: Support) => ({
      revision: 'rev1',
      bytes: 5000,
      form,
      extra,
    })),
    submit: vi.fn(async (_revision: string) => ({
      reportId: 'ovr_abc123',
      deletionCode: 'code-xyz',
    })),
    cancel: vi.fn(async () => undefined),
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
  const capture = fakeCapture();
  return {
    client,
    launches,
    capture,
    launch: (next: Launch) => {
      listener?.(next);
    },
  };
}

/** The picker of Add image…: the last one in the window, after any Replace… of a picture. */
const addInput = (): HTMLInputElement =>
  [...document.querySelectorAll<HTMLInputElement>('input[type="file"]')].at(-1)!;

/** Review, then Send in the review sheet. */
async function sendReviewed(): Promise<void> {
  await userEvent.click(screen.getByRole('button', { name: 'Review' }));
  await userEvent.click(await screen.findByRole('button', { name: 'Send' }));
}

async function mount(launch: Partial<Launch> = {}, codec: ImageCodec = fakeCodec()) {
  const harness = { ...fakes(launch), codec };
  render(
    <ReportWindow
      client={harness.client}
      launches={harness.launches}
      capture={harness.capture}
      images={codec}
    />,
  );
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
    expect(screen.getByRole('switch', { name: 'Include Recent crash reports' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it('previews a table with the replacement markers highlighted', async () => {
    await mount();
    await userEvent.click(
      within(document.querySelector<HTMLElement>('[data-item="logs"]')!).getByRole('button', {
        name: 'Preview',
      }),
    );
    const dialog = await screen.findByRole('dialog');
    const marks = [...dialog.querySelectorAll('mark')].map((mark) => mark.textContent);
    expect(marks).toEqual(['<home>', '<user>']);
  });

  it('marks a preview where names may be left, and only there', async () => {
    const { client } = await mount();
    const row = () => within(document.querySelector<HTMLElement>('[data-item="logs"]')!);
    client.preview.mockResolvedValueOnce({ ...logsPreview, namesMayBeLeft: true });
    await userEvent.click(row().getByRole('button', { name: 'Preview' }));
    const marked = await screen.findByRole('dialog', { name: 'Logs' });
    expect(
      await within(marked).findByRole('img', { name: 'Connection names may be left' }),
    ).toBeInTheDocument();
    await userEvent.click(within(marked).getByRole('button', { name: 'Close' }));
    await userEvent.click(row().getByRole('button', { name: 'Preview' }));
    const whole = await screen.findByRole('dialog', { name: 'Logs' });
    await within(whole).findByRole('table');
    expect(
      within(whole).queryByRole('img', { name: 'Connection names may be left' }),
    ).not.toBeInTheDocument();
  });

  it('opens a record of a preview whole, however long, and closes it again', async () => {
    const message = `failed for <user> ${'m'.repeat(3000)} end-of-message`;
    const { client } = await mount();
    client.preview.mockResolvedValueOnce({
      item: 'logs',
      note: '',
      namesMayBeLeft: false,
      files: [
        {
          name: 'logs/host.jsonl',
          kind: 'table',
          columns: ['Time', 'Level', 'Message', 'Fields'],
          rows: [['10:00:00.000', 'error', message, 'step=2']],
          tree: [],
          text: '',
        },
      ],
    });
    await userEvent.click(
      within(document.querySelector<HTMLElement>('[data-item="logs"]')!).getByRole('button', {
        name: 'Preview',
      }),
    );
    const preview = await screen.findByRole('dialog', { name: 'Logs' });
    expect(preview.textContent).not.toContain('end-of-message');
    await userEvent.click(within(preview).getByRole('button', { name: /^failed for/ }));
    const whole = await screen.findByRole('dialog', { name: 'logs/host.jsonl' });
    expect(whole.textContent).toContain(message);
    expect(whole.textContent).toContain('step=2');
    expect([...whole.querySelectorAll('mark')].map((mark) => mark.textContent)).toEqual(['<user>']);
    await userEvent.click(within(whole).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog', { name: 'logs/host.jsonl' })).not.toBeInTheDocument();
    expect(screen.getByRole('dialog', { name: 'Logs' })).toBeInTheDocument();
  });

  it('previews a text line by line and a tree span by span, each line whole when opened', async () => {
    const line = `  "path": "<home>/${'p'.repeat(900)}/end-of-line"`;
    const { client } = await mount();
    client.preview.mockResolvedValueOnce({
      item: 'logs',
      note: '',
      namesMayBeLeft: false,
      files: [
        {
          name: 'system.json',
          kind: 'text',
          columns: [],
          rows: [],
          tree: [],
          text: `{\n${line}\n}\n`,
        },
        {
          name: 'traces.jsonl',
          kind: 'tree',
          columns: [],
          rows: [],
          tree: [
            { depth: 0, label: 'trace abc', detail: '2 spans' },
            { depth: 1, label: 'resource.get', detail: '3ms' },
          ],
          text: '',
        },
      ],
    });
    await userEvent.click(
      within(document.querySelector<HTMLElement>('[data-item="logs"]')!).getByRole('button', {
        name: 'Preview',
      }),
    );
    const preview = await screen.findByRole('dialog', { name: 'Logs' });
    expect(within(preview).getByRole('button', { name: 'resource.get' })).toBeInTheDocument();
    expect(within(preview).getByText('3ms')).toBeInTheDocument();
    await userEvent.click(within(preview).getByRole('button', { name: /"path"/ }));
    expect((await screen.findByRole('dialog', { name: 'system.json' })).textContent).toContain(
      line,
    );
  });

  it('hides more text by collecting again with the text, and lets it be shown again', async () => {
    const { client } = await mount();
    await userEvent.type(screen.getByRole('textbox', { name: 'Text to hide' }), 'Acme');
    await userEvent.click(screen.getByRole('button', { name: 'Hide' }));
    expect(client.rebuild).toHaveBeenLastCalledWith(
      expect.objectContaining({ hideMore: ['Acme'] }),
    );
    await userEvent.click(await screen.findByRole('button', { name: 'Show again' }));
    expect(client.rebuild).toHaveBeenLastCalledWith(expect.objectContaining({ hideMore: [] }));
  });

  it('collects again when the category changes', async () => {
    const { client } = await mount();
    await userEvent.click(screen.getByRole('radio', { name: 'Slow' }));
    expect(client.rebuild).toHaveBeenLastCalledWith(expect.objectContaining({ category: 'slow' }));
  });

  it('needs a description before it sends or saves, then sends the frozen revision and shows the receipt', async () => {
    const { client } = await mount();
    const send = screen.getByRole('button', { name: 'Review' });
    expect(send).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByRole('textbox', { name: 'Title' })).toHaveFocus();
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'it broke');
    await userEvent.type(screen.getByRole('textbox', { name: 'Title' }), 'Broken');
    await userEvent.click(send);
    expect(
      await screen.findByRole('heading', { name: 'Review before sending' }),
    ).toBeInTheDocument();
    expect(client.submit).not.toHaveBeenCalled();
    expect(screen.getByText(/Exactly 5,000 bytes/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Send' }));
    expect(client.prepare).toHaveBeenCalledWith(
      expect.objectContaining({ title: 'Broken', description: 'it broke', category: 'bug' }),
      expect.objectContaining({ allowAI: false, email: '', images: [] }),
    );
    expect(client.submit).toHaveBeenCalledWith('rev1');
    expect(await screen.findByText('ovr_abc123')).toBeInTheDocument();
    expect(screen.getByText('code-xyz')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Review' })).toBeNull();
  });

  it('saves a bundle with the form and the details', async () => {
    const { client } = await mount();
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'it broke');
    await userEvent.click(screen.getByRole('button', { name: /Save bundle/ }));
    expect(client.saveBundle).toHaveBeenCalledWith(
      expect.objectContaining({ description: 'it broke' }),
      expect.objectContaining({ images: [] }),
    );
    expect(await screen.findByText(/Saved 4.0 KiB to \/tmp\/b.zip/)).toBeInTheDocument();
  });

  it('offers no external tracker and sends the e-mail only with permission', async () => {
    const { client } = await mount();
    expect(screen.queryByRole('button', { name: /github|issue/i })).toBeNull();
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'x');
    await userEvent.click(screen.getByRole('checkbox', { name: /e-mail me/ }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Reply e-mail' }), 'me@example.com');
    await userEvent.click(screen.getByRole('checkbox', { name: /approved AI tools/ }));
    await userEvent.click(screen.getByRole('button', { name: 'Review' }));
    expect(client.prepare).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ email: 'me@example.com', allowAI: true }),
    );
  });

  it('keeps Send unavailable with the host reason while Save bundle works', async () => {
    const harness = fakes();
    harness.client.begin.mockImplementation(async () =>
      draft({ unavailable: 'Your organisation turned off report upload.' }),
    );
    render(
      <ReportWindow
        client={harness.client}
        launches={harness.launches}
        capture={harness.capture}
        images={fakeCodec()}
      />,
    );
    await screen.findByText('Logs');
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'x');
    expect(screen.getByRole('button', { name: 'Review' })).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getAllByText(/turned off report upload/).length).toBeGreaterThan(0);
    expect(screen.getByRole('button', { name: /Save bundle/ })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it('says it could not confirm delivery after a failed upload, and retries the same revision without preparing again', async () => {
    const { client } = await mount();
    client.submit.mockRejectedValueOnce(new Error('timed out'));
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'x');
    await sendReviewed();
    expect(await screen.findByText('We couldn’t confirm delivery')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Send' }));
    expect(await screen.findByText('ovr_abc123')).toBeInTheDocument();
    expect(client.prepare).toHaveBeenCalledTimes(1);
    expect(client.submit).toHaveBeenCalledTimes(2);
    expect(client.submit.mock.calls.map((call) => call[0])).toEqual(['rev1', 'rev1']);
  });

  it('prepares again when the report was edited after a failed send', async () => {
    const { client } = await mount();
    client.submit.mockRejectedValueOnce(new Error('offline'));
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'x');
    await sendReviewed();
    await screen.findByText('We couldn’t confirm delivery');
    await userEvent.click(screen.getByRole('button', { name: 'Edit' }));
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'y');
    await sendReviewed();
    await screen.findByText('ovr_abc123');
    expect(client.prepare).toHaveBeenCalledTimes(2);
  });

  it('cancels a send in flight through the host', async () => {
    const { client } = await mount();
    client.prepare.mockImplementation(async () => new Promise(() => undefined));
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'x');
    await userEvent.click(screen.getByRole('button', { name: 'Review' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Cancel' }));
    expect(client.cancel).toHaveBeenCalledTimes(1);
    expect(await screen.findByText(/Cancelled/)).toBeInTheDocument();
    expect(client.submit).not.toHaveBeenCalled();
  });

  it('adds a picked image, sends its data URL, and removes it', async () => {
    const { client } = await mount();
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'x');
    const input = addInput();
    await userEvent.upload(input, new File([new Uint8Array(4)], 'shot.png', { type: 'image/png' }));
    expect(await screen.findByText(/Image 1: 10 × 8, PNG/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Review' }));
    expect(await screen.findByAltText('Image 1 as it will be sent')).toBeInTheDocument();
    expect(client.prepare).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ images: ['data:image/png;base64,AAAA'] }),
    );
  });

  it('removes an image', async () => {
    await mount();
    await userEvent.upload(
      addInput(),
      new File([new Uint8Array(4)], 'a.png', { type: 'image/png' }),
    );
    await userEvent.click(await screen.findByRole('button', { name: 'Remove' }));
    expect(screen.queryByText(/Image 1:/)).toBeNull();
  });

  it('holds Send back for an image over 2 MiB until it is made smaller', async () => {
    await mount({}, fakeCodec(3 * 1024 * 1024));
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'x');
    await userEvent.upload(
      addInput(),
      new File([new Uint8Array(4)], 'a.png', { type: 'image/png' }),
    );
    await screen.findByText(/Image 1:/);
    expect(screen.getByRole('button', { name: 'Review' })).toHaveAttribute('aria-disabled', 'true');
    await userEvent.click(screen.getByRole('button', { name: 'Make smaller' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Review' })).not.toHaveAttribute(
        'aria-disabled',
        'true',
      );
    });
  });

  it('will not send with the flight recording on, and says it is save only', async () => {
    const harness = fakes();
    harness.client.begin.mockImplementation(async () =>
      draft({ items: [item('flight', 'Flight recording', 4096)] }),
    );
    render(
      <ReportWindow
        client={harness.client}
        launches={harness.launches}
        capture={harness.capture}
        images={fakeCodec()}
      />,
    );
    await screen.findByText('Flight recording');
    expect(screen.getByText(/Save bundle only: never sent/)).toBeInTheDocument();
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'x');
    expect(screen.getByRole('button', { name: 'Review' })).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByRole('button', { name: /Save bundle/ })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it('shows the required envelope the host names', async () => {
    await mount();
    expect(screen.getByText(/darwin arm64/)).toBeInTheDocument();
    expect(screen.getByText(/identifies this installation/)).toBeInTheDocument();
  });

  it('refuses a fourth image', async () => {
    await mount();
    const input = () => addInput();
    for (let index = 0; index < 4; index += 1) {
      await userEvent.upload(
        input(),
        new File([new Uint8Array(4)], `a${index}.png`, { type: 'image/png' }),
      );
    }

    await waitFor(() => {
      expect(screen.getAllByText(/^Image \d:/)).toHaveLength(3);
    });
    expect(screen.getByRole('button', { name: 'Paste image' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it('starts again for a new launch and keeps what was typed', async () => {
    const harness = await mount();
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'typed');
    await act(async () => {
      harness.launch({ requestId: 2, category: 'slow', plugin: '', crashId: '' });
    });
    expect(harness.client.begin).toHaveBeenLastCalledWith({
      category: 'slow',
      plugin: '',
      crashId: '',
    });
    expect(screen.getByRole('textbox', { name: /What went wrong/ })).toHaveValue('typed');
    expect(screen.getByRole('radio', { name: 'Slow' })).toBeChecked();
  });

  it('takes the retro capture before it collects a Slow report, and not for another category', async () => {
    const bug = await mount();
    expect(bug.capture.retro).not.toHaveBeenCalled();
    cleanup();
    const slow = fakes({ category: 'slow' });
    const order: string[] = [];
    slow.capture.retro.mockImplementation(async () => {
      order.push('retro');
      return captureStatus();
    });
    slow.client.begin.mockImplementation(async () => {
      order.push('begin');
      return draft({ category: 'slow' });
    });
    render(<ReportWindow client={slow.client} launches={slow.launches} capture={slow.capture} />);
    await screen.findByText('Logs');
    expect(order).toEqual(['retro', 'begin']);
    expect(screen.getByText(/It was slow just now/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Record 10 seconds' })).toBeInTheDocument();
  });

  it('takes the retro capture when the category changes to Slow, and collects with it', async () => {
    const { client, capture } = await mount();
    await userEvent.click(screen.getByRole('radio', { name: 'Slow' }));
    expect(capture.retro).toHaveBeenCalledTimes(1);
    expect(client.rebuild).toHaveBeenLastCalledWith(expect.objectContaining({ category: 'slow' }));
    expect(capture.retro.mock.invocationCallOrder[0]).toBeLessThan(
      client.rebuild.mock.invocationCallOrder.at(-1)!,
    );
  });

  it('records on the launch plugin, shows the status, collects again when it ends and offers to record again', async () => {
    const harness = fakes({ category: 'slow', plugin: 'demo' });
    harness.capture.status.mockImplementation(async () => {
      return captureStatus({ mode: 'record', windowSeconds: 10 });
    });
    render(
      <ReportWindow
        client={harness.client}
        launches={harness.launches}
        capture={harness.capture}
      />,
    );
    await screen.findByText('Logs');
    await userEvent.click(screen.getByRole('button', { name: 'Record 10 seconds' }));
    expect(harness.capture.start).toHaveBeenCalledWith('demo');
    expect(
      await screen.findByText('Recording for 10 seconds; keep doing what was slow.'),
    ).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Record 10 seconds' })).toBeNull();
    const rebuilds = harness.client.rebuild.mock.calls.length;
    const again = await screen.findByRole('button', { name: 'Record again' }, { timeout: 3000 });
    expect(harness.client.rebuild.mock.calls.length).toBe(rebuilds + 1);
    expect(screen.queryByText(/Recording for 10 seconds/)).toBeNull();
    await userEvent.click(again);
    expect(harness.capture.start).toHaveBeenCalledTimes(2);
  });

  it('stops a recording at once and collects again with what it took', async () => {
    const harness = fakes({ category: 'slow' });
    render(
      <ReportWindow
        client={harness.client}
        launches={harness.launches}
        capture={harness.capture}
      />,
    );
    await screen.findByText('Logs');
    await userEvent.click(screen.getByRole('button', { name: 'Record 10 seconds' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Stop recording' }));
    expect(harness.capture.stop).toHaveBeenCalledTimes(1);
    expect(await screen.findByRole('button', { name: 'Record again' })).toBeInTheDocument();
    expect(harness.client.rebuild).toHaveBeenCalledTimes(1);
  });

  it('says why a capture could not start and keeps the draft', async () => {
    const harness = fakes({ category: 'slow' });
    harness.capture.retro.mockRejectedValue(new Error('capture: a recording is in progress'));
    render(
      <ReportWindow
        client={harness.client}
        launches={harness.launches}
        capture={harness.capture}
      />,
    );
    await screen.findByText('Logs');
    expect(screen.getByText('capture: a recording is in progress')).toBeInTheDocument();
  });

  it('does not draw the Slowness section for a bug report', async () => {
    await mount();
    expect(document.querySelector('[data-report-part="slowness"]')).toBeNull();
  });
});

// The window says what is written and not sent: the host asks before a close of the window and before a quit.
describe('a report that is not sent', () => {
  const titles = (unsaved: ReturnType<typeof vi.fn>) =>
    (unsaved.mock.lastCall?.[0] as ReadonlyArray<{ title: string }>).map((draft) => draft.title);

  async function told() {
    const harness = fakes();
    const unsaved = vi.fn(async () => undefined);
    render(
      <ReportWindow
        client={harness.client}
        launches={{ ...harness.launches, unsaved }}
        capture={harness.capture}
        images={fakeCodec()}
      />,
    );
    await screen.findByText('Logs');
    await waitFor(() => {
      expect(unsaved).toHaveBeenCalled();
    });
    expect(titles(unsaved)).toEqual([]);
    return { harness, unsaved };
  }

  it('is told to the host once something is written, and taken back when it is emptied', async () => {
    const { unsaved } = await told();
    const description = screen.getByRole('textbox', { name: /What went wrong/ });
    await userEvent.type(description, 'it broke');
    await waitFor(() => {
      expect(titles(unsaved)).toEqual(['Report a problem']);
    });
    await userEvent.clear(description);
    await waitFor(() => {
      expect(titles(unsaved)).toEqual([]);
    });
  });

  it('is not asked about again when the menu opens the window it was sent from', async () => {
    const { harness, unsaved } = await told();
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'it broke');
    await sendReviewed();
    await screen.findByText('ovr_abc123');
    await act(async () => {
      harness.launch({ requestId: 2, category: 'slow', plugin: '', crashId: '' });
    });
    await screen.findByRole('button', { name: 'Review' });
    expect(titles(unsaved)).toEqual([]);
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), ' again');
    await waitFor(() => {
      expect(titles(unsaved)).toEqual(['Report a problem']);
    });
  });

  it.each([
    [
      'sent',
      async () => {
        await sendReviewed();
        await screen.findByText('ovr_abc123');
      },
    ],
    [
      'saved as a bundle',
      async () => {
        await userEvent.click(screen.getByRole('button', { name: /Save bundle/ }));
        await screen.findByText(/Saved 4.0 KiB/);
      },
    ],
  ])('is not asked about once it was %s', async (_case, leaves) => {
    const { unsaved } = await told();
    await userEvent.type(screen.getByRole('textbox', { name: /What went wrong/ }), 'it broke');
    await leaves();
    await waitFor(() => {
      expect(titles(unsaved)).toEqual([]);
    });
  });
});
