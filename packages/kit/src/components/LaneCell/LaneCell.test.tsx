import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { laneRuns } from './aggregate';
import type { TimelineMark } from '../Timeline';
import { LaneCell, SpanCell } from './LaneCell';

const boxes = (path: string) => path.split('M').slice(1);

describe('laneRuns', () => {
  it('shows the worst tone of a column and merges neighbours', () => {
    const runs = laneRuns(
      [
        { from: 0, to: 10, label: 'a', tone: 'success' },
        { from: 2, to: 4, label: 'b', tone: 'error' },
        { from: 8, to: 10, label: 'c', shape: 'hatch' },
      ],
      [0, 10],
      10,
    );
    expect(runs.work).toEqual([
      ['error', 'M2 0h2v8h-2z'],
      ['success', 'M0 0h2v8h-2zM4 0h6v8h-6z'],
    ]);
    expect(runs.waits).toBe('');
    expect([...runs.counts]).toEqual([1, 1, 2, 2, 1, 1, 1, 1, 2, 2]);
  });

  it('keeps a span shorter than a pixel, and draws a lone wait', () => {
    const runs = laneRuns(
      [
        { from: 5, to: 5, label: 'a', tone: 'error' },
        { from: 0, to: 2, label: 'w', shape: 'hatch' },
      ],
      [0, 100],
      100,
    );
    expect(boxes(runs.work[0]![1])).toEqual(['5 0h1v8h-1z']);
    expect(runs.waits).toBe('M0 2h2v4h-2z');
  });
});

describe('LaneCell', () => {
  const spans = Array.from({ length: 5_000 }, (_, index) => ({
    from: index,
    to: index + 1,
    label: `s${String(index)}`,
    tone: index % 100 === 0 ? ('error' as const) : ('success' as const),
  }));

  it('draws more spans than pixels as one path for each tone', () => {
    const { container } = render(
      <LaneCell label="parse" domain={[0, 5_000]} spans={spans} width={200} />,
    );
    expect(container.querySelectorAll('[data-ov-part="span"]')).toHaveLength(0);
    expect(container.querySelectorAll('path')).toHaveLength(2);
    expect(
      screen.getByRole('img', { name: 'parse: 5000 spans, 0 marks: 50 failed, 4950 passed' }),
    ).toBeTruthy();
  });

  it('draws few spans as spans, with their words, and none that the domain does not reach', () => {
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 10]}
        spans={[
          { from: 1, to: 3, label: 'build', text: 'v1' },
          { from: 20, to: 30, label: 'later' },
        ]}
        marks={[{ at: 4, label: 'release' }]}
        width={200}
      />,
    );
    expect(container.querySelectorAll('[data-ov-part="span"]')).toHaveLength(1);
    expect(container.querySelector('[data-ov-part="span-text"]')?.textContent).toBe('v1');
    expect(screen.getByRole('img', { name: 'parse: build; later; release' })).toBeTruthy();
  });

  it('prints no words where spans cross one another', () => {
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 30]}
        spans={[
          { from: 0, to: 10, label: 'a', text: 'a' },
          { from: 2, to: 4, label: 'b', text: 'b' },
          { from: 5, to: 8, label: 'c', text: 'c' },
          { from: 10, to: 20, label: 'd', text: 'd' },
        ]}
        width={200}
      />,
    );
    expect(
      [...container.querySelectorAll('[data-ov-part="span-text"]')].map(
        (words) => words.textContent,
      ),
    ).toEqual(['d']);
  });

  it('draws the worst last, so that no later span or mark hides a failure', () => {
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 10]}
        spans={[
          { from: 0, to: 5, label: 'bad', tone: 'error' },
          { from: 0, to: 10, label: 'good', tone: 'success' },
        ]}
        width={200}
      />,
    );
    expect(
      [...container.querySelectorAll('[data-ov-part="span"]')].map((span) =>
        span.getAttribute('data-ov-tip'),
      ),
    ).toEqual(['good', 'bad']);
    const marks = Array.from({ length: 200 }, (_, index) => ({
      at: index,
      label: String(index),
      tone: index === 101 ? ('error' as const) : ('success' as const),
    }));
    const lane = render(<LaneCell label="marks" domain={[0, 200]} marks={marks} width={80} />);
    expect(
      lane.container.querySelector('[data-ov-part="mark"][data-ov-tone="error"]'),
    ).not.toBeNull();
  });

  it('counts by state in the name of a full lane', () => {
    const spans = Array.from({ length: 7 }, (_, index) => ({
      from: index,
      to: index + 1,
      label: 's',
      tone: index < 2 ? ('error' as const) : ('success' as const),
    }));
    render(<LaneCell label="parse" domain={[0, 7]} spans={spans} width={200} />);
    expect(
      screen.getByRole('img', { name: 'parse: 7 spans, 0 marks: 2 failed, 5 passed' }),
    ).toBeTruthy();
  });

  it('tells the span clicked, the worst where two lie', () => {
    const picked = vi.fn();
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      width: 100,
    } as DOMRect);
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 10]}
        width={100}
        onSelect={picked}
        spans={[
          { from: 0, to: 5, label: 'bad', tone: 'error' },
          { from: 0, to: 10, label: 'good', tone: 'success' },
        ]}
      />,
    );
    fireEvent.click(container.querySelector('[data-ov-part="lane-cell"]')!, { clientX: 20 });
    expect(picked).toHaveBeenLastCalledWith(expect.objectContaining({ label: 'bad' }));
    vi.restoreAllMocks();
  });

  it('takes the span under the click before a worse one beside it', () => {
    const picked = vi.fn();
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      width: 100,
    } as DOMRect);
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 100]}
        width={100}
        onSelect={picked}
        spans={[
          { from: 0, to: 50, label: 'good', tone: 'success' },
          { from: 50, to: 100, label: 'bad', tone: 'error' },
        ]}
      />,
    );
    fireEvent.click(container.querySelector('[data-ov-part="lane-cell"]')!, { clientX: 49 });
    expect(picked).toHaveBeenLastCalledWith(expect.objectContaining({ label: 'good' }));
    vi.restoreAllMocks();
  });

  it('holds no more marks than it has room for', () => {
    const marks = Array.from({ length: 1_000 }, (_, at) => ({ at, label: 'x' }));
    const { container } = render(
      <LaneCell label="parse" domain={[0, 1_000]} marks={marks} width={80} />,
    );
    expect(container.querySelectorAll('[data-ov-part="mark"]')).toHaveLength(10);
  });
});

describe('a lane with a mark on a bar', () => {
  const spans = [{ from: 0, to: 100, label: 'Live', text: 'abc123', tone: 'success' as const }];
  const at = (
    clientX: number,
    marks: readonly TimelineMark[] = [
      { at: 40, label: 'Release failed', id: 'r1', tone: 'error' as const },
    ],
  ) => {
    const picked = vi.fn();
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      width: 200,
    } as DOMRect);
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 100]}
        width={200}
        spans={spans}
        marks={marks}
        onSelect={picked}
        onSelectMark={picked}
      />,
    );
    fireEvent.click(container.querySelector('[data-ov-part="lane-cell"]')!, { clientX });
    vi.restoreAllMocks();
    return picked;
  };

  it('takes a mark with an id over the span under it, anywhere on the mark', () => {
    for (const clientX of [80, 85, 75]) {
      expect(at(clientX)).toHaveBeenCalledWith({
        at: 40,
        label: 'Release failed',
        id: 'r1',
        tone: 'error',
      });
    }
  });

  it('takes the span beside the mark, and under a mark with no id', () => {
    expect(at(100)).toHaveBeenCalledWith(spans[0]);
    expect(at(80, [{ at: 40, label: 'Release failed' }])).toHaveBeenCalledWith(spans[0]);
  });

  it('without onSelectMark takes a press on a mark as before: its span, or nothing, and the row has it', () => {
    const picked = vi.fn();
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      width: 200,
    } as DOMRect);
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 100]}
        width={200}
        spans={[{ from: 0, to: 30, label: 'Live' }]}
        marks={[
          { at: 10, label: 'On it', id: 'a' },
          { at: 60, label: 'Alone', id: 'b' },
        ]}
        onSelect={picked}
      />,
    );
    const lane = container.querySelector('[data-ov-part="lane-cell"]')!;
    expect(fireEvent.click(lane, { clientX: 20 })).toBe(false);
    expect(picked).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ label: 'Live' }));
    // Not prevented: the click is the row's.
    expect(fireEvent.click(lane, { clientX: 120 })).toBe(true);
    expect(picked).toHaveBeenCalledOnce();
    vi.restoreAllMocks();
  });

  it('takes the mark that is pressed, not a worse one beside it', () => {
    const pressed = { at: 40, label: 'Warned', id: 'w', tone: 'warning' as const };
    const worse = { at: 42.5, label: 'Failed', id: 'e', tone: 'error' as const };
    expect(at(80, [pressed, worse])).toHaveBeenCalledWith(pressed);
    expect(
      at(80, [
        { at: 40, label: 'No id', tone: 'error' },
        { at: 42.5, label: 'Muted', id: 'm', tone: 'muted' as const },
      ]),
    ).toHaveBeenCalledWith(spans[0]);
  });

  it('takes no mark that the domain leaves undrawn', () => {
    expect(
      at(200, [{ at: 100.5, label: 'Outside', id: 'o', tone: 'error' as const }]),
    ).toHaveBeenCalledWith(spans[0]);
  });

  it('takes the mark that the tip of a room of marks names', () => {
    const marks = Array.from({ length: 40 }, (_, index) => ({
      at: index * 2.5,
      label: `m${String(index)}`,
      id: String(index),
      tone: index % 4 === 1 ? ('error' as const) : ('muted' as const),
    }));
    const picked = vi.fn();
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      width: 80,
    } as DOMRect);
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 100]}
        width={80}
        spans={spans}
        marks={marks}
        onSelectMark={picked}
      />,
    );
    expect(container.querySelector('[data-ov-tip="m5 and 3 more"]')).not.toBeNull();
    fireEvent.click(container.querySelector('[data-ov-part="lane-cell"]')!, {
      clientX: 12.5 * 0.8,
    });
    expect(picked).toHaveBeenCalledWith(marks[5]);
    vi.restoreAllMocks();
  });

  it('keeps a span narrower than a mark clickable beside one', () => {
    const thin = { from: 40, to: 40.5, label: 'Blink' };
    const picked = vi.fn();
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      width: 200,
    } as DOMRect);
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 100]}
        width={200}
        spans={[thin]}
        marks={[{ at: 42, label: 'Failed', id: 'f' }]}
        onSelect={picked}
        onSelectMark={picked}
      />,
    );
    fireEvent.click(container.querySelector('[data-ov-part="lane-cell"]')!, { clientX: 80.5 });
    expect(picked).toHaveBeenCalledWith(thin);
    vi.restoreAllMocks();
  });

  it('is no higher for words that are not drawn', () => {
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 30]}
        width={200}
        spans={[
          { from: 0, to: 20, label: 'a', text: 'a' },
          { from: 10, to: 25, label: 'b', text: 'b' },
          { from: 40, to: 50, label: 'c', text: 'c' },
        ]}
      />,
    );
    expect(container.querySelector('[data-ov-text]')).toBeNull();
  });

  const room = (container: HTMLElement) => {
    const text = container.querySelector<HTMLElement>('[data-ov-part="span-text"]')!;
    return [text.style.getPropertyValue('--_skip'), text.style.getPropertyValue('--_room')];
  };

  it('gives the words the longest stretch that is free of marks', () => {
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 100]}
        width={200}
        spans={spans}
        marks={[
          { at: 10, label: 'a' },
          { at: 30, label: 'b' },
        ]}
      />,
    );
    expect(room(container)).toEqual(['30', '70']);
    const free = render(<LaneCell label="parse" domain={[0, 100]} width={200} spans={spans} />);
    expect(room(free.container)).toEqual(['', '']);
  });

  it('draws every bar of a lane as high as the one with words, and none of a lane without words', () => {
    const { container } = render(
      <LaneCell
        label="parse"
        domain={[0, 30]}
        width={200}
        spans={[
          { from: 0, to: 10, label: 'a', text: 'a' },
          { from: 10, to: 20, label: 'b' },
          { from: 20, to: 25, label: 'c', open: true },
        ]}
      />,
    );
    expect(
      [...container.querySelectorAll('[data-ov-part="span"], [data-ov-part="tail"]')].map((bar) =>
        bar.hasAttribute('data-ov-text'),
      ),
    ).toEqual([true, true, true, true]);
    const plain = render(
      <LaneCell
        label="parse"
        domain={[0, 30]}
        width={200}
        spans={[{ from: 0, to: 10, label: 'a' }]}
      />,
    );
    expect(plain.container.querySelector('[data-ov-text]')).toBeNull();
  });
});

describe('SpanCell', () => {
  it('draws no span that is not in its domain', () => {
    const { container } = render(
      <>
        <SpanCell
          label="a"
          domain={[0, 10]}
          span={{ from: Number.NaN, to: 5, label: 'x' }}
          width={96}
        />
        <SpanCell label="b" domain={[0, 10]} span={{ from: 20, to: 30, label: 'y' }} width={96} />
      </>,
    );
    expect(container.querySelectorAll('[data-ov-part="span"]')).toHaveLength(0);
  });

  it('says the span and its figure', () => {
    render(
      <SpanCell
        label="parse"
        domain={[0, 10]}
        span={{ from: 2, to: 5, label: 'build' }}
        value="3 s"
        width={96}
      />,
    );
    expect(screen.getByRole('img', { name: 'parse: build, 3 s' })).toBeTruthy();
  });
});
