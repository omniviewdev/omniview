import { afterEach, test, vi } from 'vitest';
import assert from 'node:assert/strict';
import { cleanup, render, screen } from '@testing-library/react';
import { RootBoundary } from '../RootBoundary';
import { installUiTelemetry } from '../index';
import { ATTR, EVENT, LOCAL, METRIC } from '../registry';
import type { FetchHost } from '../traceTransport';
import type { TelemetryRecord } from '../types';
import { FakeEnv, FakeTime } from './fakes';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const THROWN = 'cannot read the widget spec of /home/someone/secret.yaml';

function Thrower(): never {
  throw new TypeError(THROWN);
}

/** The boundary's own console line, and nothing else: React's own report of the caught error goes to `onCaughtError`. */
function assertLogged(logged: { mock: { calls: unknown[][] } }): void {
  assert.equal(logged.mock.calls.length, 1);
  const [message, error, componentStack] = logged.mock.calls[0];
  assert.equal(message, '[window] the window failed to render');
  assert.ok(error instanceof TypeError);
  assert.equal(error.message, THROWN);
  assert.match(String(componentStack), /^\n\s+at Thrower /);
}

test('a throw in a root child draws the fallback and records ui.error with source root_boundary', async () => {
  const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
  const caught = vi.fn();
  const time = new FakeTime();
  const envelopes: Array<{ records: TelemetryRecord[] }> = [];
  const telemetry = installUiTelemetry({
    ingest: async (payload) => {
      envelopes.push(JSON.parse(payload));
    },
    getSurface: () => 'resource_list',
    level: 'local',
    env: new FakeEnv(time),
    clock: time,
    timers: time,
    fetchHost: { fetch: () => undefined } satisfies FetchHost,
  });

  render(
    <RootBoundary
      report={telemetry.boundary({ source: 'root_boundary' })}
      fallback={<p>The window failed.</p>}
    >
      <Thrower />
    </RootBoundary>,
    { onCaughtError: caught },
  );

  assert.ok(screen.getByText('The window failed.'));
  assertLogged(logged);
  assert.equal(caught.mock.calls.length, 1);
  await telemetry.flush();
  const records = envelopes.flatMap((e) => e.records);
  const event = records.find((r) => r.kind === 'event' && r.name === EVENT.UI_ERROR);
  assert.ok(event?.kind === 'event');
  assert.equal(event.attrs[ATTR.ERROR_SOURCE], 'root_boundary');
  assert.equal(event.attrs[ATTR.UI_ERROR_TYPE], 'type_error');
  assert.equal(event.attrs[ATTR.UI_SURFACE], 'resource_list');
  assert.ok(
    !String(event.attrs[ATTR.ERROR_MESSAGE]).includes('someone'),
    'the uploadable message is scrubbed',
  );
  assert.ok(
    event.local?.[LOCAL.ERROR_RAW_MESSAGE]?.toString().includes('/home/someone/secret.yaml'),
    'the raw message stays in the local fields',
  );
  assert.ok(
    event.local?.[LOCAL.ERROR_COMPONENT_STACK],
    'the component stack stays in the local fields',
  );
  const count = records.find((r) => r.kind === 'metric' && r.name === METRIC.UI_ERROR_COUNT);
  assert.ok(count?.kind === 'metric');
  assert.equal(count.attrs[ATTR.ERROR_SOURCE], 'root_boundary');
  await telemetry.dispose();
});

test('a report that throws still leaves the fallback drawn', () => {
  const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
  render(
    <RootBoundary
      report={() => {
        throw new Error('report');
      }}
      fallback={<p>Fallback</p>}
    >
      <Thrower />
    </RootBoundary>,
    { onCaughtError: vi.fn() },
  );
  assert.ok(screen.getByText('Fallback'));
  assertLogged(logged);
});

test('children that render are drawn as they are', () => {
  render(
    <RootBoundary fallback={<p>Fallback</p>}>
      <p>Content</p>
    </RootBoundary>,
  );
  assert.ok(screen.getByText('Content'));
  assert.equal(screen.queryByText('Fallback'), null);
});
