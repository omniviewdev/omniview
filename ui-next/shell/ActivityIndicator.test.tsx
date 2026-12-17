import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { activity } from './activity';
import { installPopover, teardown } from './notices/testing';
import { StaticShell } from './testing';

afterEach(teardown);

it('keeps background work visible through completion, ticking only while running details are on screen', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'performance'] });
  installPopover();
  render(<StaticShell registration={{ plugin: { name: 'Acme' } }} />);
  const bar = within(screen.getByRole('contentinfo', { name: 'Status bar' }));
  const name = /^Background activity/;
  const idleTimers = vi.getTimerCount();
  expect(bar.queryByRole('button', { name })).toBeNull();

  const task = await act(() => activity.start('Read records'));
  const trigger = bar.getByRole('button', { name });
  expect(trigger).toHaveTextContent('Read records');
  expect(vi.getTimerCount()).toBe(idleTimers);
  fireEvent.click(trigger);
  const panel = screen.getByRole('dialog', { name });
  expect(panel).toHaveFocus();
  const details = within(panel);
  expect(details.getByRole('progressbar', { name: 'Read records' })).not.toHaveAttribute('aria-valuenow');
  act(() => {
    task.update('Scanning', 2, 8);
    vi.advanceTimersByTime(3000);
  });
  expect(trigger).toHaveAccessibleName(/Read records.*2 of 8/);
  expect(trigger).toHaveAccessibleDescription(/Scanning.*1 running/);
  expect(trigger).toHaveTextContent('2 of 8');
  expect(details.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '25');
  expect(details.getByText('3 s')).toBeVisible();

  const other = await act(() => activity.start('Sync'));
  expect(trigger).toHaveTextContent('2 running');
  expect(details.getAllByRole('progressbar')).toHaveLength(2);
  expect(vi.getTimerCount()).toBe(idleTimers + 1);
  fireEvent.keyDown(panel, { key: 'Escape' });
  expect(trigger).toHaveFocus();
  expect(vi.getTimerCount()).toBe(idleTimers);

  act(() => {
    other.finish('cancelled');
    vi.advanceTimersByTime(2000);
  });
  fireEvent.click(trigger);
  const reopened = screen.getByRole('dialog', { name });
  expect(within(reopened).getByText('5 s')).toBeVisible();
  act(() => {
    task.finish('failed', 'Connection timed out');
  });
  expect(trigger).toHaveTextContent(/Failed/);
  expect(reopened).toHaveFocus();
  expect(within(reopened).queryByRole('progressbar')).toBeNull();
  const recent = within(reopened).getByRole('list', { name: 'Recent' });
  expect(recent).toHaveTextContent(/Read records.*Failed.*5 s.*Scanning.*2 of 8.*Connection timed out.*Sync.*Cancelled/);
  expect(vi.getTimerCount()).toBe(idleTimers);
});
