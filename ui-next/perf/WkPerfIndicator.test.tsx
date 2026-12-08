import { Call } from '@wailsio/runtime';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { attachWkPerf, wkperfStatusItem } from './wkperf';
import { createWkPerfStore, WATCH_INTERVAL_MS, type WkPerfHost } from './store';
import { bootStatus, statusPayload } from './testing';
import { WkPerfIndicator } from './WkPerfIndicator';

type Page = Window & { __omniviewWKPerf?: unknown };

function fakeHost() {
  let listener: ((data: unknown) => void) | undefined;
  const host = {
    onStatus: vi.fn<WkPerfHost['onStatus']>((next) => {
      listener = next;
      return () => {
        listener = undefined;
      };
    }),
    status: vi.fn<WkPerfHost['status']>(async () => undefined),
    revealTrace: vi.fn<WkPerfHost['revealTrace']>(async () => undefined),
    copy: vi.fn<WkPerfHost['copy']>(async () => true),
  };
  const emit = (data: unknown) => {
    act(() => {
      listener?.(data);
    });
  };

  return { host, emit };
}

const acme = { key: 'plugin:acme', role: 'plugin', name: 'acme', pid: 7, cpu: [2, 4, 3], rss: [200.2, 200.4, 200.5] };
const hostProcess = { key: 'host', role: 'host', name: '', pid: 1, cpu: [10, 12], rss: [300, 305.4] };
const client = { kind: 'wkperf', agent: 'wkperf-wails', conns: 2, sinceMs: 56_000 };
const cpuCapture = { kind: 'cpu', startMs: 50_000, durationMs: 30_000 };

function setup(boot = bootStatus) {
  const feed = fakeHost();
  const store = createWkPerfStore(boot, feed.host);
  const view = render(<WkPerfIndicator store={store} />);
  return { ...feed, store, view };
}

const trigger = (name: string | RegExp) => screen.getByRole('button', { name });

// jsdom has the Popover API's methods and not its `:popover-open` state, so a panel it "shows" stays `display: none` and out of the accessibility tree. The kit draws a fixed box in an engine without the API, which is what these tests read.
const showPopover = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'showPopover');

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'setTimeout', 'clearTimeout'] });
  Object.defineProperty(HTMLElement.prototype, 'showPopover', { value: undefined, configurable: true, writable: true });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  delete (window as Page).__omniviewWKPerf;
  if (showPopover !== undefined) {
    Object.defineProperty(HTMLElement.prototype, 'showPopover', showPopover);
  }
});

describe('the item in the bar', () => {
  it('is the profiler\'s glyph in a button named for assistive technology, and draws no word', () => {
    setup();

    const button = trigger('Profiling, idle');
    expect(button.querySelector('svg[data-ov-glyph="activity"]')).not.toBeNull();
    expect(button.textContent).toBe('');
    expect(button.getAttribute('aria-haspopup')).toBe('dialog');
    expect(button.getAttribute('aria-busy')).toBeNull();
    // The tip is the name and nothing more.
    expect(button.getAttribute('data-ov-tip')).toBe('Profiling, idle');
  });

  it('turns the loader while a capture runs, and counts the programs attached', () => {
    const { emit } = setup();

    emit(statusPayload({ clients: [client, { kind: 'inspector', agent: '', conns: 1, sinceMs: 57_000 }], captures: [cpuCapture] }));

    const button = trigger('Profiling, capturing CPU, 2 clients');
    expect(button.querySelector('svg[data-ov-glyph="loader-circle"]')).not.toBeNull();
    expect(button.querySelector('svg[data-ov-glyph="activity"]')).toBeNull();
    expect(button.getAttribute('aria-busy')).toBe('true');
    expect(button.getAttribute('data-ov-busy')).toBe('true');
    expect(button.querySelector('svg[data-ov-glyph="plug"]')).not.toBeNull();
    expect(button.textContent).toBe('2');
  });

  it('marks what the recorder lost: a warning for events it was sent and could not keep, an error for a trace it could not write', () => {
    const { emit } = setup();

    emit(statusPayload({ seq: 2, trace: { dropped: 3 } }));
    expect(trigger('Profiling, idle, events dropped').querySelector('svg[data-ov-glyph="status-warning"]')).not.toBeNull();

    emit(statusPayload({ seq: 3, trace: { failed: true } }));
    expect(trigger('Profiling, idle, trace write failed').querySelector('svg[data-ov-glyph="status-error"]')).not.toBeNull();
  });

  it('is the stopped glyph, an image and not a button, when the host launched with no recorder', () => {
    const feed = fakeHost();
    render(<WkPerfIndicator store={createWkPerfStore(undefined, feed.host)} />);

    const mark = screen.getByRole('img', { name: 'Profiling off' });
    expect(mark.querySelector('svg[data-ov-glyph="circle-minus"]')).not.toBeNull();
    expect(mark.getAttribute('data-ov-tip')).toBe('Profiling off');
    expect(screen.queryByRole('button')).toBeNull();
    expect(feed.host.onStatus).not.toHaveBeenCalled();
  });
});

describe('the detail it opens', () => {
  it('lays out the trace, the clients, the captures and the processes under short names, and says no sentence', () => {
    const { emit } = setup();
    emit(statusPayload({ clients: [client], captures: [cpuCapture], processes: [hostProcess, acme], trace: { bytes: 2048, events: 4512, marks: 812, dropped: 0, rejected: 0, failed: false, rate: [30, 38] } }));

    fireEvent.click(trigger(/^Profiling/));

    const panel = screen.getByRole('dialog', { name: 'Profiling, capturing CPU, 1 client' });
    expect(within(panel).getAllByRole('heading', { level: 3 }).map((heading) => heading.textContent)).toEqual(['Trace', 'Clients', 'Captures', 'Processes']);
    const trace = within(panel).getByRole('heading', { level: 3, name: 'Trace' }).closest('[data-ov-part="section-card"]')!;
    expect(trace.textContent).toContain('1:01');
    expect(trace.textContent).toContain('2.0 KiB');
    expect(trace.textContent).toContain('4,512');
    expect(trace.textContent).toContain('812');
    expect(trace.textContent).toContain('38/s');
    expect(trace.textContent).toContain('127.0.0.1:50321');
    expect(within(panel).getByRole('list', { name: 'Clients' }).textContent).toBe('wkperf-wails0:05');
    expect(within(panel).getByRole('list', { name: 'Captures' }).textContent).toContain('0:11 / 0:30');
    expect(within(panel).getByRole('progressbar', { name: 'CPU capture' }).getAttribute('aria-valuenow')).toBe(String((11_000 / 30_000) * 100));
    expect(within(panel).getByRole('img', { name: 'Host CPU, 12%' })).toBeTruthy();
    expect(within(panel).getByRole('img', { name: 'Host memory, 305 MiB' })).toBeTruthy();
    expect(within(panel).getByRole('img', { name: 'acme CPU, 3%' })).toBeTruthy();
    for (const buttonName of ['Copy trace path', 'Reveal trace']) {
      expect(within(panel).getByRole('button', { name: buttonName })).toBeTruthy();
    }

    // No sentence anywhere: every piece of text is a name, a number or an address.
    for (const piece of panel.textContent.match(/[A-Za-z][A-Za-z-]*( [A-Za-z][A-Za-z-]*)+/g) ?? []) {
      expect(piece, piece).toMatch(/^(WebContent|[a-z]+-[a-z]+ \d)$/);
    }
  });

  it('shows a section with nothing in it as its heading and a zero, and the processes only when the host reads them', () => {
    const { emit } = setup();
    emit(statusPayload());

    fireEvent.click(trigger('Profiling, idle'));

    const panel = screen.getByRole('dialog');
    const sections = within(panel).getAllByRole('heading', { level: 3 }).map((heading) => heading.closest('[data-ov-part="section-card"]')?.querySelector('[data-ov-part="meta"]')?.textContent);
    expect(sections).toEqual(['1:01', '0', '0']);
    expect(within(panel).queryByRole('list')).toBeNull();
    expect(within(panel).queryByText('Processes')).toBeNull();
  });

  it('asks the host to keep the detail coming while it is open, and stops when it is closed', () => {
    const { host } = setup();
    expect(host.status).toHaveBeenCalledTimes(1);
    expect(host.status).toHaveBeenLastCalledWith(false);

    fireEvent.click(trigger('Profiling, idle'));
    expect(host.status).toHaveBeenCalledTimes(2);
    expect(host.status).toHaveBeenLastCalledWith(true);

    act(() => {
      vi.advanceTimersByTime(WATCH_INTERVAL_MS);
    });
    expect(host.status).toHaveBeenCalledTimes(3);

    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
    act(() => {
      vi.advanceTimersByTime(10 * WATCH_INTERVAL_MS);
    });
    expect(host.status).toHaveBeenCalledTimes(3);
  });

  it('follows the host while it is open', () => {
    const { emit } = setup();
    fireEvent.click(trigger('Profiling, idle'));
    expect(screen.queryByRole('img', { name: 'Host CPU, 12%' })).toBeNull();

    emit(statusPayload({ seq: 2, processes: [hostProcess] }));
    expect(screen.getByRole('img', { name: 'Host CPU, 12%' })).toBeTruthy();

    emit(statusPayload({ seq: 3, processes: [{ ...hostProcess, cpu: [10, 12, 55] }] }));
    expect(screen.getByRole('img', { name: 'Host CPU, 55%' })).toBeTruthy();
  });

  it('copies the path of the trace, shows the check for a moment, and asks the host to reveal it', async () => {
    const { host } = setup();
    fireEvent.click(trigger('Profiling, idle'));

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copy trace path' }));
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(host.copy).toHaveBeenCalledExactlyOnceWith(bootStatus.trace);
    expect(screen.getByRole('button', { name: 'Copy trace path' }).querySelector('svg[data-ov-glyph="check"]')).not.toBeNull();
    act(() => {
      vi.advanceTimersByTime(1600);
    });
    expect(screen.getByRole('button', { name: 'Copy trace path' }).querySelector('svg[data-ov-glyph="copy"]')).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Reveal trace' }));
    expect(host.revealTrace).toHaveBeenCalledTimes(1);
  });
});

describe('what the bar costs while the host measures', () => {
  /** The commits of the tree and the time React spent in them: what a Profiler reports. */
  function profiled(open: boolean) {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);
    const commits: number[] = [];
    render(
      <Profiler id="bar" onRender={(_id, _phase, actual) => commits.push(actual)}>
        <WkPerfIndicator store={store} />
      </Profiler>,
    );
    if (open) {
      fireEvent.click(trigger('Profiling, idle'));
    }

    const mounted = commits.length;
    return { feed, commits, mounted };
  }

  it('commits nothing for a minute of statuses that change only numbers while it is closed', () => {
    const { feed, commits, mounted } = profiled(false);

    for (let seq = 1; seq <= 60; seq += 1) {
      feed.emit(statusPayload({ seq, processes: [hostProcess], trace: { bytes: seq * 1000, events: seq * 40, marks: seq, dropped: 0, rejected: 0, failed: false, rate: [seq] } }));
    }

    expect(commits.length - mounted).toBe(0);
    // One change of what the bar draws is one commit.
    feed.emit(statusPayload({ seq: 61, captures: [cpuCapture] }));
    expect(commits.length - mounted).toBe(1);
  });

  it('commits once for each status while the detail is open, and each commit is the detail\'s alone', () => {
    const { feed, commits, mounted } = profiled(true);
    const opened = commits.length;
    expect(opened).toBeGreaterThanOrEqual(mounted);

    for (let seq = 1; seq <= 60; seq += 1) {
      feed.emit(statusPayload({ seq, processes: [hostProcess, acme], clients: [client], trace: { bytes: seq * 1000, events: seq * 40, marks: seq, dropped: 0, rejected: 0, failed: false, rate: [seq] } }));
    }

    // The first status brings the face a client; after it, one commit for each of the other 59.
    expect(commits.length - opened).toBe(60);
  });
});

describe('where it is drawn', () => {
  const noHost: WkPerfHost = { onStatus: () => () => undefined, status: async () => undefined, revealTrace: async () => undefined, copy: async () => false };

  it('is in no build but the profiling build, whatever the page holds', () => {
    (window as Page).__omniviewWKPerf = { attach: vi.fn(), mark: vi.fn(), status: bootStatus };

    expect(wkperfStatusItem(noHost)).toBeUndefined();
  });

  it('is in the profiling build, and reads what the host told the page', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);
    (window as Page).__omniviewWKPerf = { attach: vi.fn(), mark: vi.fn(), status: bootStatus };

    render(<>{wkperfStatusItem(noHost)}</>);

    expect(screen.getByRole('button', { name: 'Profiling, idle' })).toBeTruthy();
  });

  it('is in the profiling build with no probe in the page too, as the stopped mark: a profiling build launched with no controls', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);

    render(<>{wkperfStatusItem(noHost)}</>);

    expect(screen.getByRole('img', { name: 'Profiling off' })).toBeTruthy();
  });
});

describe('the probe', () => {
  it('is handed the window\'s own Wails runtime in the profiling build, and never in another', () => {
    const page = { attach: vi.fn(), mark: vi.fn(), status: bootStatus };
    (window as Page).__omniviewWKPerf = page;

    expect(attachWkPerf()).toBeUndefined();
    expect(page.attach).not.toHaveBeenCalled();

    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);

    expect(attachWkPerf()).toBe(page);
    expect(page.attach).toHaveBeenCalledExactlyOnceWith(Call.ByName);
  });
});
