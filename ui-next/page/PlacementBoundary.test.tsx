import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { PlacementBoundary, PlacementReportContext, type PlacementReport } from './PlacementBoundary';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function Thrower(): never {
  throw new Error('the plugin threw');
}

describe('PlacementBoundary reports to the window', () => {
  it('tells the window\'s report of a failure, with the plugin it names, beside onError', () => {
    const report = vi.fn<PlacementReport>();
    const onError = vi.fn();
    render(
      <PlacementReportContext value={report}>
        <PlacementBoundary placement="acme page widgets" plugin="acme" onError={onError} fallback={() => <p>Failed</p>}>
          <Thrower />
        </PlacementBoundary>
      </PlacementReportContext>,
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
    );

    expect(report.mock.calls[0][2]).toBeUndefined();
    expect(logged.mock.calls.some(([message]) => String(message).includes('[placements] terminal menu failed to render'))).toBe(true);
  });

  it('draws the fallback and keeps its own report when the window\'s report throws, or when there is none', () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const onError = vi.fn();
    render(
      <PlacementReportContext value={() => {
        throw new Error('report');
      }}>
        <PlacementBoundary placement="a" onError={onError} fallback={() => <p>First</p>}>
          <Thrower />
        </PlacementBoundary>
      </PlacementReportContext>,
    );
    render(
      <PlacementBoundary placement="b" fallback={() => <p>Second</p>}>
        <Thrower />
      </PlacementBoundary>,
    );

    expect(screen.getByText('First')).toBeTruthy();
    expect(screen.getByText('Second')).toBeTruthy();
    expect(onError).toHaveBeenCalledTimes(1);
  });
});
