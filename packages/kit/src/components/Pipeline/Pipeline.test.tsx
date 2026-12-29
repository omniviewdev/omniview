import { fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { describe, expect, it, vi } from 'vitest';
import { Pipeline, type PipelineStage } from './Pipeline';
import * as examples from './Pipeline.examples';

const start: PipelineStage = {
  id: 'start',
  label: 'Prepare',
  status: 'Done',
  role: 'healthy',
  elapsed: '0:04',
};
const check: PipelineStage = {
  id: 'check',
  label: 'Check',
  status: 'Working',
  role: 'progress',
  elapsed: '0:07',
};
const wait: PipelineStage = {
  id: 'wait',
  label: 'Review',
  status: 'Queued',
  role: 'progress',
  queued: true,
};
const end: PipelineStage = { id: 'end', label: 'Publish', status: 'On hold', role: 'attention' };

const stage = (name: RegExp) => screen.getByRole('button', { name });
// React selects the prefixed event in a DOM with WebkitAnimation but no AnimationEvent.
const animationEnd =
  !('AnimationEvent' in window) && 'WebkitAnimation' in document.documentElement.style
    ? 'webkitAnimationEnd'
    : 'animationend';

describe('Pipeline', () => {
  it('draws and describes the same fork and join; an explicit source list can omit edges or leave a stage independent', () => {
    const columns = [
      [start],
      [check, wait],
      [
        end,
        { ...check, id: 'copy', label: 'Copy', from: ['wait', 'wait', 'start'] },
        { ...wait, id: 'other', label: 'Archive', from: [] },
      ],
    ];
    const { container } = render(
      <Pipeline label="Review stages" columns={columns} onSelect={vi.fn()} />,
    );
    expect(stage(/^Prepare/).getAttribute('aria-description')).toBeNull();
    expect(stage(/^Check/).getAttribute('aria-description')).toBe('Depends on: Prepare');
    expect(stage(/^Review/).getAttribute('aria-description')).toBe('Depends on: Prepare');
    expect(stage(/^Publish/).getAttribute('aria-description')).toBe('Depends on: Check, Review');
    expect(stage(/^Copy/).getAttribute('aria-description')).toBe('Depends on: Review');
    expect(stage(/^Archive/).getAttribute('aria-description')).toBeNull();

    // In a three-stage column the middle stage is at half height. Only the bottom branch feeds it.
    const connections = container.querySelectorAll('[data-ov-part="connections"]');
    const endpoints = (index: number) =>
      Array.from(connections.item(index).querySelectorAll('path'), (path) => {
        const points = path
          .getAttribute('d')!
          .match(/[\d.]+/g)!
          .map(Number);
        return [points[1], points.at(-1)];
      });
    expect(endpoints(0)).toEqual([
      [50, 25],
      [50, 75],
    ]);
    expect(endpoints(1)).toEqual([
      [25, expect.closeTo(100 / 6)],
      [75, expect.closeTo(100 / 6)],
      [75, 50],
    ]);
  });

  it('keeps every stage reachable and follows connected branches without changing the selection on arrow keys', () => {
    const onSelect = vi.fn();
    const columns = [[start], [check, wait], [{ ...end, from: ['wait'] }]];
    const { rerender } = render(
      <Pipeline label="Review stages" columns={columns} selectedId="start" onSelect={onSelect} />,
    );
    const publish = stage(/^Publish/);
    publish.focus();
    fireEvent.keyDown(publish, { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(stage(/^Review/));
    fireEvent.keyDown(stage(/^Review/), { key: 'ArrowUp' });
    expect(document.activeElement).toBe(stage(/^Check/));
    fireEvent.keyDown(stage(/^Check/), { key: 'ArrowDown' });
    fireEvent.keyDown(stage(/^Review/), { key: 'ArrowRight' });
    expect(document.activeElement).toBe(publish);
    expect(onSelect).not.toHaveBeenCalled();
    expect(screen.getAllByRole('button').every((button) => button.tabIndex === 0)).toBe(true);
    fireEvent.click(publish);
    expect(onSelect.mock.calls).toEqual([['end']]);
    expect(screen.getByRole('button', { pressed: true })).toBe(stage(/^Prepare Done 0:04$/));
    rerender(
      <Pipeline label="Review stages" columns={columns} selectedId="end" onSelect={onSelect} />,
    );
    expect(screen.getByRole('button', { pressed: true })).toBe(publish);
    expect(document.activeElement).toBe(publish);
  });

  it('does not connect across an empty column', () => {
    const { container } = render(
      <Pipeline label="Independent stages" columns={[[start], [], [check]]} onSelect={vi.fn()} />,
    );
    expect(stage(/^Check/).getAttribute('aria-description')).toBeNull();
    expect(container.querySelector('[data-ov-part="connections"]')).toBeNull();
  });

  it('spins only work under way, never a clock or a historical stage', () => {
    const columns = [[start], [check, wait], [end]];
    const { container, rerender } = render(
      <Pipeline label="Review stages" columns={columns} onSelect={vi.fn()} />,
    );
    const moving = () => container.querySelectorAll('[data-ov-icon-motion="spin"]');
    expect(moving()).toHaveLength(0);
    expect(stage(/^Check/).querySelector('[data-ov-glyph="loader-circle"]')).not.toBeNull();
    rerender(<Pipeline label="Review stages" columns={columns} live onSelect={vi.fn()} />);
    expect(moving()).toHaveLength(1);
    expect(stage(/^Check/).contains(moving().item(0))).toBe(true);
    expect(stage(/^Review/).querySelector('[data-ov-glyph="clock"]')).not.toBeNull();
    rerender(<Pipeline label="Review stages" columns={columns} live={false} onSelect={vi.fn()} />);
    expect(moving()).toHaveLength(0);
  });

  it('limits motion across parallel branches without hiding work or counting queued stages', () => {
    const copies = Array.from({ length: 6 }, (_, index) => ({
      ...check,
      id: `copy-${index}`,
      label: `Copy ${index}`,
    }));
    const { container, rerender } = render(
      <Pipeline label="Copies" columns={[[wait, check], copies]} live onSelect={vi.fn()} />,
    );
    const moving = () =>
      Array.from(container.querySelectorAll('[data-ov-icon-motion="spin"]'), (node) =>
        node.closest('button'),
      );
    expect(moving()).toEqual([stage(/^Check/), stage(/^Copy 0/), stage(/^Copy 1/)]);
    const last = stage(/^Copy 5 Working/);
    last.focus();
    rerender(<Pipeline label="Copies" columns={[[wait, start], copies]} live onSelect={vi.fn()} />);
    expect(moving()).toEqual([stage(/^Copy 0/), stage(/^Copy 1/), stage(/^Copy 2/)]);
    expect(document.activeElement).toBe(last);
    expect(last.getAttribute('aria-description')).toBe('Depends on: Review, Prepare');
  });

  it('settles consecutive handoffs in place without restarting a continuing loader or moving focus', () => {
    const onSelect = vi.fn();
    const view = (
      first: PipelineStage,
      second: PipelineStage,
      selectedId = 'check',
      live = true,
    ) => (
      <Pipeline
        label="Handoff"
        columns={[[first], [second]]}
        selectedId={selectedId}
        onSelect={onSelect}
        live={live}
      />
    );
    const { container, rerender } = render(view(check, wait));
    const button = stage(/^Check/);
    button.focus();
    const loader = button.querySelector('[data-ov-icon-motion="spin"]')!;
    const artwork = loader.firstElementChild;
    const words = screen.getByText('Working');
    const clock = stage(/^Review/).querySelector('svg')!;
    const motion = () => words.getAttribute('data-ov-settle');
    expect(container.querySelector('[data-ov-settle]')).toBeNull();

    const verifying = { ...check, status: 'Verifying' };
    const reviewing = { ...wait, status: 'Reviewing', queued: false };
    rerender(view(verifying, reviewing));
    const first = motion();
    expect(first).not.toBeNull();
    expect(screen.getByText('Verifying')).toBe(words);
    expect(loader.parentElement!.hasAttribute('data-ov-settle')).toBe(false);
    expect(stage(/^Review/).querySelector('[data-ov-icon-motion="spin"]')).toBe(clock);
    expect(clock.parentElement!.hasAttribute('data-ov-settle')).toBe(true);
    expect(container.querySelector('[data-ov-part="change"]')).toBeNull();
    rerender(view({ ...verifying, elapsed: '0:08' }, reviewing, 'wait'));
    expect(motion()).toBe(first);

    // A silent animation must be consumed, not lengthened when a user restores motion.
    fireEvent(words, Object.assign(new Event(animationEnd, { bubbles: true }), { elapsedTime: 0 }));
    expect(motion()).toBeNull();

    const saving = { ...check, status: 'Saving' };
    const approved: PipelineStage = { ...reviewing, role: 'healthy', status: 'Approved' };
    rerender(view(saving, approved, 'wait'));
    expect(motion()).not.toBeNull();
    expect(motion()).not.toBe(first);
    expect(button.querySelector('[data-ov-icon-motion="spin"]')!.firstElementChild).toBe(artwork);
    expect(document.activeElement).toBe(button);
    expect(container.querySelector('[data-ov-part="change"]')).toBeNull();
    rerender(view(saving, approved, 'wait', false));
    expect(container.querySelector('[data-ov-settle]')).toBeNull();
    rerender(view(saving, approved, 'wait'));
    expect(container.querySelector('[data-ov-settle]')).toBeNull();
  });

  it('shows a wide batch immediately without playing a wave of status changes', () => {
    const copies = Array.from({ length: 32 }, (_, index) => ({
      ...wait,
      id: `review-${index}`,
      label: `Review ${index}`,
    }));
    const { container, rerender } = render(
      <Pipeline label="Copies" columns={[copies]} live onSelect={vi.fn()} />,
    );
    const done = copies.map((stage): PipelineStage => ({
      ...stage,
      role: 'healthy',
      status: 'Done',
      queued: false,
    }));
    rerender(<Pipeline label="Copies" columns={[done]} live onSelect={vi.fn()} />);
    expect(stage(/^Review 31 Done$/)).not.toBeNull();
    expect(container.querySelector('[data-ov-settle], [data-ov-part="change"]')).toBeNull();
  });

  it('signals a single live status change once, not a mount, clock tick, selection, bulk update or seek', () => {
    const onSelect = vi.fn();
    const view = (
      first: PipelineStage,
      second: PipelineStage,
      selectedId: string,
      isLive = true,
    ) => (
      <Pipeline
        label="Checks"
        columns={[[first], [second]]}
        selectedId={selectedId}
        onSelect={onSelect}
        live={isLive}
      />
    );
    const { container, rerender } = render(view(start, check, 'start'));
    const signal = () => container.querySelector('[data-ov-part="change"]');
    expect(signal()).toBeNull();
    const step = { ...check, status: 'Verifying' };
    rerender(view(start, step, 'start'));
    const first = signal();
    expect(stage(/^Check/).contains(first)).toBe(true);
    rerender(view(start, { ...step, elapsed: '0:08' }, 'check'));
    expect(signal()).toBe(first);
    fireEvent(first!, new Event(animationEnd, { bubbles: true }));
    expect(signal()).toBeNull();
    rerender(view(start, { ...step, elapsed: '0:09' }, 'start'));
    expect(signal()).toBeNull();
    const done: PipelineStage = { ...step, status: 'Done', role: 'healthy' };
    rerender(view(start, done, 'check'));
    expect(signal()).not.toBeNull();
    expect(signal()).not.toBe(first);
    rerender(view({ ...start, status: 'Retrying' }, check, 'start'));
    expect(signal()).toBeNull();
    rerender(view(start, done, 'check', false));
    rerender(view(start, check, 'check', false));
    expect(signal()).toBeNull();
    rerender(view(start, check, 'check'));
    expect(signal()).toBeNull();
  });
});

for (const [name, Example] of Object.entries(examples)) {
  it(`offers named stage controls without accessibility violations in ${name}`, async () => {
    const { container } = render(<Example />);
    if (name === 'LivePlayground') {
      fireEvent.click(screen.getByRole('button', { name: 'Open playground' }));
    }

    const stages = within(
      screen.getByRole('group', { name: name === 'LivePlayground' ? 'Run stages' : /\S/ }),
    );
    const choice = stages.getAllByRole('button', { pressed: false }).at(0)!;
    fireEvent.click(choice);
    expect(stages.getByRole('button', { pressed: true })).toBe(choice);
    const result = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
    });
    expect(result.violations.map((violation) => violation.id)).toEqual([]);
  });
}
