import { vi } from 'vitest';
import type { UpdateClient } from './types';
import { addListener } from '../../listen';

// Test support only: nothing in the product imports this file. The host's update service in memory, as the wire gives it.

export function wireStatus(over: Readonly<Record<string, unknown>> = {}): Record<string, unknown> {
  return {
    state: 'idle',
    mode: 'automatic',
    version: '1.0.0',
    availableVersion: '',
    error: '',
    channel: 'stable',
    switchTarget: '',
    canceled: false,
    releaseUrl: '',
    lastCheckedAt: '2026-12-20T12:00:00Z',
    unsupportedReason: '',
    ...over,
  };
}

export const available = (over: Readonly<Record<string, unknown>> = {}) =>
  wireStatus({ state: 'available', availableVersion: '1.1.0', ...over });

export const gadgetUpdate = {
  pluginID: 'gadget',
  name: 'Gadget',
  installedVersion: '1.0.0',
  version: '1.2.0',
  channel: 'stable',
  registry: 'Omniview Registry',
  artifactChecksum: '',
  release: { version: '1.2.0', previousRevision: 'r1' },
  staysOn: '',
  waitsFor: 0,
  waitsForTabs: 0,
  waitsForOthers: '',
};

export type FakeHost = ReturnType<typeof fakeHost>;

export function fakeHost(initial: Record<string, unknown> = wireStatus()) {
  const listeners = new Map<string, Set<(data: unknown) => void>>();
  // As the wire gives it: a list may be left out.
  const plugins: {
    available?: unknown[];
    applied?: unknown[];
    failed?: unknown[];
    blocked?: unknown[];
  } = {};
  const channels: Record<string, unknown> = { current: 'stable', options: [], error: '' };
  const held = { status: initial, plugins, work: [] as unknown[], channels };
  const client = {
    status: vi.fn<UpdateClient['status']>(async () => held.status),
    check: vi.fn<UpdateClient['check']>(async () => undefined),
    download: vi.fn<UpdateClient['download']>(async () => undefined),
    cancel: vi.fn<UpdateClient['cancel']>(async () => undefined),
    activeWork: vi.fn<UpdateClient['activeWork']>(async () => held.work),
    restart: vi.fn<UpdateClient['restart']>(async () => undefined),
    listChannels: vi.fn<UpdateClient['listChannels']>(async () => held.channels),
    switchChannel: vi.fn<UpdateClient['switchChannel']>(async () => undefined),
    showUpdates: vi.fn<UpdateClient['showUpdates']>(async () => undefined),
    // No notes, as for every release before there were any.
    releaseNotes: vi.fn<UpdateClient['releaseNotes']>(async () => '[]'),
    pluginUpdates: vi.fn<UpdateClient['pluginUpdates']>(async () => held.plugins),
    openURL: vi.fn<UpdateClient['openURL']>(async () => undefined),
    install: vi.fn<UpdateClient['install']>(async () => undefined),
    on: (event: string, listener: (data: unknown) => void) => {
      const set = listeners.get(event) ?? new Set();
      listeners.set(event, set);
      return addListener(set, listener);
    },
  } satisfies UpdateClient;
  return {
    client,
    held,
    emit: (event: string, data?: unknown) => {
      for (const listener of [...(listeners.get(event) ?? [])]) {
        listener(data);
      }
    },
    /** The host changes its status and says so. */
    changed(status: Record<string, unknown>) {
      held.status = status;
      this.emit('update/status_changed', status);
    },
  };
}
