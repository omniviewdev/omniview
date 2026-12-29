import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { perfMark, perfSpan, ProfiledWindow } from './perfMark';

type ProbedWindow = Window & {
  __omniviewWKPerf?: { mark: (stage: string, detail?: Record<string, number>) => void };
};

const probe = () => {
  const mark = vi.fn<(stage: string, detail?: Record<string, number>) => void>();
  (window as ProbedWindow).__omniviewWKPerf = { mark };
  return mark;
};

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  delete (window as ProbedWindow).__omniviewWKPerf;
});

describe('perfMark', () => {
  it('marks the stage with its detail in the profiling build', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);
    const mark = probe();

    perfMark('page.hold.start', { ms: 12 });

    expect(mark).toHaveBeenCalledExactlyOnceWith('page.hold.start', { ms: 12 });
  });

  it('marks nothing in a build that is not the profiling build, though a probe is in the page', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', false);
    const mark = probe();

    perfMark('page.hold.start', { ms: 12 });

    expect(mark).not.toHaveBeenCalled();
  });

  it('does not fail where no profiler launched the host: the page has no probe', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);

    expect(() => {
      perfMark('page.hold.start');
    }).not.toThrow();
  });
});

describe('perfSpan', () => {
  it('marks the start, and the end with the milliseconds between them and its own detail, in the profiling build', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);
    const mark = probe();
    vi.spyOn(performance, 'now').mockReturnValueOnce(100).mockReturnValueOnce(340);

    const end = perfSpan('page.hold');
    expect(mark).toHaveBeenCalledExactlyOnceWith('page.hold.start', undefined);
    end({ deadline: 1 });

    expect(mark).toHaveBeenLastCalledWith('page.hold.end', { deadline: 1, ms: 240 });
  });

  it('marks nothing and reads no clock in a build that is not the profiling build', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', false);
    const mark = probe();
    const now = vi.spyOn(performance, 'now');

    perfSpan('page.hold')({ deadline: 1 });

    expect(mark).not.toHaveBeenCalled();
    expect(now).not.toHaveBeenCalled();
  });
});

describe('ProfiledWindow', () => {
  it('draws its children and nothing else, in the profiling build and out of it', () => {
    for (const profiling of [true, false]) {
      vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', profiling);
      expect(
        renderToStaticMarkup(
          createElement(ProfiledWindow, null, createElement('main', null, 'window')),
        ),
        String(profiling),
      ).toBe('<main>window</main>');
    }
  });

  it('is not a Profiler outside the profiling build: its result is its children, as given', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', false);
    const child = createElement('main');

    expect(ProfiledWindow({ children: child })).toBe(child);
  });

  it('is a Profiler named for the window in the profiling build', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);
    const child = createElement('main');
    const profiled = ProfiledWindow({ children: child }) as {
      props: { id: string; children: unknown };
    };

    expect(profiled.props.id).toBe('window');
    expect(profiled.props.children).toBe(child);
  });
});
