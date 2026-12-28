import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { PENDING_DELAY_MS } from '@omniviewdev/kit';
import { PAGE_HOLD_MS, SettleContext, useReportSettled, WindowSettledContext } from './settle';

// A page tells the host that it has something to show. The host gives the page a function to call; a page nobody waits for is given none.

function Page({ settled }: { readonly settled: boolean }) {
  useReportSettled(settled);
  return null;
}

afterEach(cleanup);

describe('useReportSettled', () => {
  it('calls what the host gave when the page settles, once, and not while it has not', () => {
    const report = vi.fn();
    const view = render(
      <SettleContext value={report}>
        <Page settled={false} />
      </SettleContext>,
    );
    expect(report).not.toHaveBeenCalled();

    view.rerender(
      <SettleContext value={report}>
        <Page settled />
      </SettleContext>,
    );
    expect(report).toHaveBeenCalledTimes(1);

    view.rerender(
      <SettleContext value={report}>
        <Page settled />
      </SettleContext>,
    );
    expect(report).toHaveBeenCalledTimes(1);
  });

  it('calls it in the first commit of a page that is settled when it mounts', () => {
    const report = vi.fn();
    render(
      <SettleContext value={report}>
        <Page settled />
      </SettleContext>,
    );

    expect(report).toHaveBeenCalledTimes(1);
  });

  it('tells the window too, with a tab waiting or none, and only once the page has settled', () => {
    const report = vi.fn();
    const windowSettled = vi.fn();
    const view = render(
      <WindowSettledContext value={windowSettled}>
        <SettleContext value={report}>
          <Page settled={false} />
        </SettleContext>
      </WindowSettledContext>,
    );
    expect(windowSettled).not.toHaveBeenCalled();

    view.rerender(
      <WindowSettledContext value={windowSettled}>
        <SettleContext value={report}>
          <Page settled />
        </SettleContext>
      </WindowSettledContext>,
    );
    expect(windowSettled).toHaveBeenCalledTimes(1);
    expect(report).toHaveBeenCalledTimes(1);

    cleanup();
    render(
      <WindowSettledContext value={windowSettled}>
        <Page settled />
      </WindowSettledContext>,
    );
    expect(windowSettled).toHaveBeenCalledTimes(2);
  });

  it('does nothing where nobody waits', () => {
    expect(() => render(<Page settled />)).not.toThrow();
    expect(() =>
      render(
        <SettleContext value={null}>
          <Page settled />
        </SettleContext>,
      ),
    ).not.toThrow();
  });
});

describe('the hold', () => {
  it("ends exactly when a skeleton would show, so a person never sees the new page's empty body", () => {
    expect(PAGE_HOLD_MS).toBe(PENDING_DELAY_MS);
  });
});
