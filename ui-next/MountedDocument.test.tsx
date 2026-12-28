// @vitest-environment jsdom
import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MountedDocument } from './MountedDocument';

const sweepSessions = vi.hoisted(() => vi.fn(async () => undefined));
vi.mock('../packages/omniviewdev-runtime/src/signals/ids', () => ({ sweepSessions }));
vi.mock('@omniviewdev/runtime/api', () => ({ ExtensionDiagnosticsClient: {} }));
vi.mock('@omniviewdev/runtime/runtime', () => ({ Events: { On: () => () => undefined } }));
vi.mock('../packages/omniviewdev-runtime/src/documentObservation', () => ({
  developmentDocument: false,
  observeDocument: () => () => undefined,
}));

afterEach(cleanup);

describe('a document that has just started', () => {
  it.each(['report', 'settings'] as const)(
    'closes the signal sessions that the last page of the %s window left',
    (role) => {
      render(<MountedDocument role={role} />);

      expect(sweepSessions).toHaveBeenCalled();
    },
  );
});
