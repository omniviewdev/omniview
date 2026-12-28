import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  PlacementBoundary,
  PlacementReportContext,
  type PlacementReport,
} from './PlacementBoundary';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function Thrower(): never {
  throw new Error('the plugin threw');
}

/** React's own report of a caught error goes to `onCaughtError`, so the console holds the boundary's lines and nothing else. */
const quiet = { onCaughtError: () => undefined };

/** The boundary's own console line for `placement`: its message, the thrown error and the component stack. */
function expectLogged(call: unknown[] | undefined, placement: string): void {
  expect(call).toHaveLength(3);
  const [message, error, componentStack] = call!;
  expect(message).toBe(`[placements] ${placement} failed to render`);
  expect(error).toBeInstanceOf(Error);
  expect((error as Error).message).toBe('the plugin threw');
  expect(String(componentStack)).toMatch(/^\n\s+at Thrower /);
}

describe('PlacementBoundary reports to the window', () => {
  it("tells the window's report of a failure, with the plugin it names, beside onError", () => {
    const report = vi.fn<PlacementReport>();
    const onError = vi.fn();
    render(
      <PlacementReportContext value={report}>
        <PlacementBoundary
          placement="acme page widgets"
          plugin="acme"
          onError={onError}
          fallback={() => <p>Failed</p>}
        >
          <Thrower />
        </PlacementBoundary>
      </PlacementReportContext>,
      quiet,
    );

    expect(screen.getByText('Failed')).toBeTruthy();
    expect(onError).toHaveBeenCalledTimes(1);
    expect(report).toHaveBeenCalledTimes(1);
    const [error, info, plugin] = report.mock.calls[0];
    expect((error as Error).message).toBe('the plugin threw');
    expect(typeof info.componentStack).toBe('string');
    expect(plugin).toBe('acme');
  });

  it('reports with no plugin when its owner names none, and still logs when there is no onError', () => {
    const report = vi.fn<PlacementReport>();
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    render(
      <PlacementReportContext value={report}>
        <PlacementBoundary placement="terminal menu" fallback={() => <p>Failed</p>}>
          <Thrower />
        </PlacementBoundary>
      </PlacementReportContext>,
      quiet,
    );

    expect(report.mock.calls[0][2]).toBeUndefined();
    expect(logged).toHaveBeenCalledTimes(1);
    expectLogged(logged.mock.calls[0], 'terminal menu');
  });

  it("draws the fallback and keeps its own report when the window's report throws, or when there is none", () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const onError = vi.fn();
    render(
      <PlacementReportContext
        value={() => {
          throw new Error('report');
        }}
      >
        <PlacementBoundary placement="a" onError={onError} fallback={() => <p>First</p>}>
          <Thrower />
        </PlacementBoundary>
      </PlacementReportContext>,
      quiet,
    );
    render(
      <PlacementBoundary placement="b" fallback={() => <p>Second</p>}>
        <Thrower />
      </PlacementBoundary>,
      quiet,
    );

    expect(screen.getByText('First')).toBeTruthy();
    expect(screen.getByText('Second')).toBeTruthy();
    expect(onError).toHaveBeenCalledTimes(1);
    // `a` has an onError, so only `b` writes to the console.
    expect(logged).toHaveBeenCalledTimes(1);
    expectLogged(logged.mock.calls[0], 'b');
  });
});
