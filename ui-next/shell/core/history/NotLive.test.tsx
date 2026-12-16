import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createFollowerDouble, type FollowerDouble } from '../../../testing/followerDouble';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import { NOT_LIVE, NotLive, NotLiveMark } from './NotLive';

// The mark of a page that follows the history and is not told when it changes: the kit's stale mark, which appears once the page has been not live for the kit's grace and not before, and says nothing in words on the page.

const GRACE_MS = 10_000;
const NORTH = { pluginID: 'acme', connectionID: 'north' };
let follower: FollowerDouble;
beforeEach(() => {
  vi.useFakeTimers();
  follower = createFollowerDouble();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const mark = (): HTMLElement | null => screen.queryByRole('img', { name: NOT_LIVE });

describe('the mark of a page that is not live', () => {
  it('is drawn once the follower has said that the page is not live for as long as the kit waits, and goes when it is live again', () => {
    follower.live(false);
    const { container } = render(<NotLive changes={follower.follower} />);
    expect(mark(), 'a page that has not been told for a moment is on its way to being told').toBeNull();
    act(() => {
      vi.advanceTimersByTime(GRACE_MS);
    });
    expect(mark()).not.toBeNull();
    expect(mark()?.getAttribute('data-ov-tip')).toBe(NOT_LIVE);
    expectNoProse(container);

    act(() => {
      follower.live(true);
    });
    expect(mark()).toBeNull();
  });

  it('is drawn, as for a page that is not told, while the watch leaves out connections that the links of a page reach, and goes when it names them all: what is shown through them may be out of date', () => {
    follower.complete(false);
    render(<NotLive changes={follower.follower} target={NORTH} />);
    act(() => {
      vi.advanceTimersByTime(GRACE_MS);
    });
    expect(mark()).not.toBeNull();

    act(() => {
      follower.complete(true);
    });
    expect(mark()).toBeNull();
  });

  it('is never drawn for a page that is told within the grace, so a page that is starting does not flash it', () => {
    follower.live(false);
    render(<NotLive changes={follower.follower} />);
    act(() => {
      vi.advanceTimersByTime(GRACE_MS - 1);
      follower.live(true);
      vi.advanceTimersByTime(GRACE_MS);
    });
    expect(mark()).toBeNull();
  });

  it('asks the follower for the connection it is given, and for every connection when none', () => {
    render(<NotLive changes={follower.follower} target={NORTH} />);
    expect(follower.listening()).toEqual({ changes: 0, live: 1 });
    cleanup();
    expect(follower.listening().live, 'it lets go of what it watched when the page goes').toBe(0);
  });

  it('is the same mark for a page that keeps whether it is live itself', () => {
    const { rerender } = render(<NotLiveMark live={false} />);
    act(() => {
      vi.advanceTimersByTime(GRACE_MS);
    });
    expect(mark()).not.toBeNull();
    rerender(<NotLiveMark live />);
    expect(mark()).toBeNull();
  });
});
