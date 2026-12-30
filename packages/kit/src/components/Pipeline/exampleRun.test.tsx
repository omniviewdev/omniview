import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { LivePlayground } from './Pipeline.examples';
import { frameAt, parseShape, schedule } from './exampleRun';

describe('run playground data', () => {
  it('starts independent work at zero and waits for the last input of each join', () => {
    const run = schedule([
      [{ id: 'read', seconds: 2 }],
      [
        { id: 'process', seconds: 3 },
        { id: 'cover', seconds: 4, from: [] },
      ],
      [
        { id: 'join', seconds: 1 },
        { id: 'preview', seconds: 2, from: ['cover'] },
      ],
    ]);
    expect(run.duration).toBe(6);
    const frame = frameAt(run, 4);
    expect(frame.currentId).toBe('preview');
    expect(frame.next).toBe(5);
    expect(frame.timeline).toMatchObject([
      { value: 'Complete', duration: '0:02' },
      { value: 'Running', duration: '0:02', spans: [{ from: 2, to: 4, open: true }] },
      { value: 'Complete', duration: '0:04' },
      { value: 'Queued' },
      { value: 'Running', duration: '0:00' },
    ]);
    expect(frameAt(run, 5).currentId).toBe('join');
  });

  it('skips only blocked paths at the failure, without drawing time for work that never ran', () => {
    const run = schedule([
      [
        { id: 'bad', seconds: 2, fail: true },
        { id: 'ok', seconds: 4 },
      ],
      [
        { id: 'join', seconds: 20 },
        { id: 'copy', seconds: 1, from: ['ok'] },
      ],
      [{ id: 'save', seconds: 20 }],
    ]);
    expect(run.duration).toBe(5);
    expect(frameAt(run, 1).columns[1]?.[0]?.status).toBe('Queued');
    const failure = frameAt(run, 2);
    expect(failure.timeline.map((row) => row.value)).toEqual([
      'Failed',
      'Running',
      'Skipped',
      'Queued',
      'Skipped',
    ]);
    expect(failure.timeline[2]?.spans).toBeUndefined();
    expect(failure.timeline[4]?.duration).toBeUndefined();
    expect(frameAt(run, 4).currentId).toBe('copy');
    expect(frameAt(run, 5).currentId).toBe('bad');
  });

  it.each([
    ['[', /JSON/],
    [' '.repeat(8193), /8192/],
    ['[[]]', /1–4/],
    ['[[null]]', /object/],
    ['[[{"id":"a","seconds":1}],[{"id":"a","seconds":2}]]', /unique/],
    ['[[{"id":"a","seconds":1,"from":["a"]}]]', /previous column/],
    ['[[{"id":"a","seconds":1}],[{"id":"b","seconds":1,"from":["a","a"]}]]', /distinct/],
    ['[[{"id":"a","seconds":1e300}]]', /seconds/],
    ['[[{"id":"a","seconds":0.5}]]', /seconds/],
    ['[[{"id":"a","seconds":1,"fail":"false"}]]', /fail/],
    ['[[{"id":"a","seconds":1,"form":[]}]]', /Unknown/],
  ])('rejects invalid or unsafe shapes (%#)', (text, reason) => {
    expect(parseShape(text)).toMatchObject({ error: expect.stringMatching(reason) });
  });
});

const command = (name: string) => screen.getByRole('button', { name });
const stages = () => within(screen.getByRole('group', { name: 'Run stages' }));

describe('LivePlayground', () => {
  it('runs only during playback and stops when closed or complete', () => {
    vi.useFakeTimers();
    try {
      render(<LivePlayground />);
      expect(screen.queryByRole('tree')).toBeNull();
      fireEvent.click(command('Open playground'));
      fireEvent.click(command('Play'));
      act(() => {
        vi.advanceTimersByTime(1000);
      });
      fireEvent.click(command('Pause'));
      act(() => {
        vi.advanceTimersByTime(5000);
      });
      expect(stages().getByRole('button', { name: /Running 0:01$/, pressed: true })).toBeTruthy();
      fireEvent.click(command('Play'));
      fireEvent.click(command('Close playground'));
      expect(vi.getTimerCount()).toBe(0);
      fireEvent.click(command('Open playground'));
      fireEvent.click(command('Edit JSON'));
      fireEvent.change(screen.getByRole('textbox'), {
        target: { value: '[[{"id":"short","seconds":1}]]' },
      });
      fireEvent.click(command('Apply JSON'));
      fireEvent.click(command('Play'));
      act(() => {
        vi.advanceTimersByTime(1000);
      });
      expect(stages().getByRole('button', { name: 'short Complete 0:01' })).toBeTruthy();
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it('pins across views, keeps the last valid preview and follows again on a new shape', () => {
    render(<LivePlayground />);
    fireEvent.click(command('Open playground'));
    fireEvent.click(command('Edit JSON'));
    const field = screen.getByRole('textbox');
    const edit = (value: string) => fireEvent.change(field, { target: { value } });
    edit('[[{"id":"one","seconds":3}],[{"id":"two","seconds":1}]]');
    fireEvent.click(command('Apply JSON'));
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Run timing' })).getByRole('button', {
        name: /^one/,
      }),
    );
    fireEvent.click(command('Step'));
    edit('[[]]');
    expect(field.getAttribute('aria-invalid')).toBe('true');
    expect(command('Apply JSON').getAttribute('aria-disabled')).toBe('true');
    expect(stages().getByRole('button', { name: 'one Complete 0:03', pressed: true })).toBeTruthy();
    expect(screen.getByRole('treeitem', { selected: true }).textContent).toContain('one');
    fireEvent.click(command('Follow live'));
    expect(stages().getByRole('button', { name: /^two/, pressed: true })).toBeTruthy();
    fireEvent.click(screen.getByRole('treeitem', { selected: true }));
    edit('[[{"id":"replacement","seconds":2}]]');
    fireEvent.click(command('Apply JSON'));
    expect(
      stages().getByRole('button', { name: 'replacement Running 0:00', pressed: true }),
    ).toBeTruthy();
    expect(command('Follow live').getAttribute('aria-pressed')).toBe('true');
  });
});
