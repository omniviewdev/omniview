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

function Thrower(): never {
  throw new TypeError('cannot read the widget spec of /home/someone/secret.yaml');
}

test('a throw in a root child draws the fallback and records ui.error with source root_boundary', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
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
    <RootBoundary report={telemetry.boundary({ source: 'root_boundary' })} fallback={<p>The window failed.</p>}>
      <Thrower />
    </RootBoundary>,
  );

  assert.ok(screen.getByText('The window failed.'));
  await telemetry.flush();
  const records = envelopes.flatMap((e) => e.records);
  const event = records.find((r) => r.kind === 'event' && r.name === EVENT.UI_ERROR);
  assert.ok(event?.kind === 'event');
  assert.equal(event.attrs[ATTR.ERROR_SOURCE], 'root_boundary');
  assert.equal(event.attrs[ATTR.UI_ERROR_TYPE], 'type_error');
  assert.equal(event.attrs[ATTR.UI_SURFACE], 'resource_list');
  assert.ok(!String(event.attrs[ATTR.ERROR_MESSAGE]).includes('someone'), 'the uploadable message is scrubbed');
  assert.ok(event.local?.[LOCAL.ERROR_RAW_MESSAGE]?.toString().includes('/home/someone/secret.yaml'), 'the raw message stays in the local fields');
  assert.ok(event.local?.[LOCAL.ERROR_COMPONENT_STACK], 'the component stack stays in the local fields');
  const count = records.find((r) => r.kind === 'metric' && r.name === METRIC.UI_ERROR_COUNT);
  assert.ok(count?.kind === 'metric');
  assert.equal(count.attrs[ATTR.ERROR_SOURCE], 'root_boundary');
  await telemetry.dispose();
});

test('a report that throws still leaves the fallback drawn', () => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  render(
    <RootBoundary report={() => {
      throw new Error('report');
    }} fallback={<p>Fallback</p>}>
      <Thrower />
    </RootBoundary>,
  );
  assert.ok(screen.getByText('Fallback'));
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
