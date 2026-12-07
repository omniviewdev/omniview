import { Call } from '@wailsio/runtime';
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { attachWkPerf, wkperfStatusItem } from './wkperf';
import { describeWkPerf, WkPerfIndicator, type WkPerfStatus } from './WkPerfIndicator';

const recording: WkPerfStatus = { trace: '/private/wkperf/trace.ndjson', listener: 'http://127.0.0.1:50321', inspector: false };

type Page = Window & { __omniviewWKPerf?: unknown };

/** What the host's boot script leaves in the page of a profiler-launched host. */
const probe = (status: WkPerfStatus) => ({ attach: vi.fn(), mark: vi.fn(), status });

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  delete (window as Page).__omniviewWKPerf;
});

describe('what the indicator says', () => {
  it('says the host records, and tells where its trace goes and where its listener is', () => {
    const face = describeWkPerf(recording);

    expect(face.role).toBe('running');
    expect(face.word).toBe('Profiling');
    expect(face.tip.split('\n')).toEqual(['WKPerf profiling is on', 'Trace: /private/wkperf/trace.ndjson', 'Listener: http://127.0.0.1:50321']);
  });

  it('says there is no listener when the host launched with none, and that the Inspector was asked for when it was', () => {
    const quiet = describeWkPerf({ ...recording, listener: '', inspector: true });

    expect(quiet.tip.split('\n')).toEqual(['WKPerf profiling is on', 'Trace: /private/wkperf/trace.ndjson', 'Listener: none', 'Native Inspector: requested']);
    expect(describeWkPerf(recording).tip).not.toContain('Inspector');
  });

  it('says a profiling build launched with no controls records nothing, so that it is not taken for a recording one', () => {
    const face = describeWkPerf(undefined);

    expect(face.role).toBe('stopped');
    expect(face.word).toBe('Profiling off');
    expect(face.tip).toContain('Nothing is recorded');
    expect(face.tip).not.toContain('Trace:');
  });
});

describe('the status in the bar', () => {
  it('is one status of the kit: its role, its word, and the facts in its tip', () => {
    render(<WkPerfIndicator status={recording} />);

    const indicator = screen.getByText('Profiling');
    expect(indicator).toHaveAttribute('data-ov-role', 'running');
    expect(indicator).toHaveAttribute('data-wkperf-part', 'indicator');
    expect(indicator).toHaveAttribute('data-ov-tip', describeWkPerf(recording).tip);
  });

  it('is a stopped status, with its own words, when nothing records', () => {
    render(<WkPerfIndicator status={undefined} />);

    const indicator = screen.getByText('Profiling off');
    expect(indicator).toHaveAttribute('data-ov-role', 'stopped');
    expect(indicator).toHaveAttribute('data-ov-tip', describeWkPerf(undefined).tip);
  });
});

describe('where it is drawn', () => {
  it('is in no build but the profiling build, whatever the page holds', () => {
    (window as Page).__omniviewWKPerf = probe(recording);

    expect(wkperfStatusItem()).toBeUndefined();
  });

  it('is in the profiling build, and reads what the host told the page', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);
    (window as Page).__omniviewWKPerf = probe(recording);

    render(<>{wkperfStatusItem()}</>);

    expect(screen.getByText('Profiling')).toHaveAttribute('data-ov-tip', describeWkPerf(recording).tip);
  });

  it('is in the profiling build with no probe in the page too, as the off one: a profiling build launched with no controls', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);

    render(<>{wkperfStatusItem()}</>);

    expect(screen.getByText('Profiling off')).toHaveAttribute('data-ov-role', 'stopped');
  });
});

describe('the probe', () => {
  it('is handed the window\'s own Wails runtime in the profiling build, and never in another', () => {
    const page = probe(recording);
    (window as Page).__omniviewWKPerf = page;

    expect(attachWkPerf()).toBeUndefined();
    expect(page.attach).not.toHaveBeenCalled();

    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);

    expect(attachWkPerf()).toBe(page);
    expect(page.attach).toHaveBeenCalledExactlyOnceWith(Call.ByName);
  });
});
