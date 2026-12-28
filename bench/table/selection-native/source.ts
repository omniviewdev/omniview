import { useSyncExternalStore } from 'react';
import { CollectionRootSource } from '#host-runtime/resource/v2/extensionRoot';
import golden from '#corpus';
import { type HostRecord, type ResolvedResourceTarget } from '#host-runtime/ui/v2';

// Stub the read transport at the owner hooks, not the Kubernetes list/target code.
export * from '#host-runtime/ui/v2';

export const rowCount = 5_025;
export const connection = { id: 'bench-local', name: 'Selection fixture' };
const target: ResolvedResourceTarget = {
  targetId: 'target-1',
  target: {
    route: { connection: connection.id },
    provider: 'kubernetes',
    authority: 'local:selection-fixture',
    type: 'k8s:/pods',
    scope: [],
    representation: 'kubernetes.object.v1/v1',
  },
};
const {
  targetId,
  target: { route, provider, authority, type, representation },
} = target;
const refetch = async () => {};
const dimensions = ['namespace', 'name'].map((name) => ({ name, allowEmpty: false }));
const resourceTypes = {
  data: [
    {
      type,
      queryDimensions: dimensions,
      capabilities: [
        { operation: 'enumerate', scope: [] },
        { operation: 'sourceUpdates', scope: [] },
        {
          operation: 'delete',
          scope: dimensions.map(({ name }) => ({ dimension: name, match: 'any' })),
        },
      ],
    },
  ],
  error: null,
  refetch,
};
const acquired = { data: target, error: null, refetch };
const ready = { phase: 'connected', connect: refetch, retry: refetch };
const connections = { connections: { data: [connection], isPending: false } };
const metadata = {
  snapshot: undefined,
  transportAvailable: false,
  supported: false,
  isLoading: false,
  error: null,
};
const firstPage = {
  resources: { error: null, isFetching: false, isSuccess: false },
  isAcquiredRequestCurrent: false,
};

export function useConnectionReadiness() {
  return ready;
}
export function useConnections() {
  return connections;
}
export function useConnectionMetadata() {
  return metadata;
}
export function useResourceTypes() {
  return { resourceTypes };
}
export function useResolvedResourceTarget() {
  return acquired;
}
export function useResources({ collection }: { collection?: boolean }) {
  const current = useSyncExternalStore(subscribe, readCollection);
  return collection ? current : firstPage;
}

const witnesses = new CollectionRootSource(
  'kubernetes',
  connection.id,
  'selection-native',
  targetId,
  provider,
  authority,
  type,
);
const members = new Map<string, HostRecord>();
const listeners = new Set<() => void>();
const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
};
const templates = golden.captures
  .flatMap((capture) => capture.rows.map((row) => row.object))
  .filter((object) => !('deletionTimestamp' in object.metadata));
const namespaceOf = (index: number) => `ns-${index % 12}`;
const nameOf = (index: number) => `pod-${String(index).padStart(5, '0')}`;
export const tailName = nameOf(rowCount - 1);

function recordAt(index: number): HostRecord {
  const template = templates[index % templates.length]!;
  const name = nameOf(index);
  const namespace = namespaceOf(index);
  const uid = `selection-fixture:${index}`;
  return {
    key: `row:${index}`,
    addressKey: `address:${index}`,
    targetId,
    route,
    record: {
      reference: {
        address: {
          provider,
          authority,
          type,
          scope: [{ dimension: 'namespace', value: namespace }],
          id: name,
        },
        incarnation: uid,
      },
      representation: { id: representation!, revision: representation! },
      sourceRevision: '1',
      coverage: { kind: 'complete', paths: [] },
      body: {
        ...template,
        metadata: { ...template.metadata, name, namespace, uid, resourceVersion: '1' },
      },
    },
  };
}

function install(record: HostRecord) {
  witnesses.remember(record, record.record.sourceRevision);
  members.set(record.key, record);
  return record;
}

function collectionOf(records: readonly HostRecord[]) {
  return {
    resources: {
      data: { records, sourcePage: { count: { kind: 'exact', value: String(rowCount) } } },
      error: null,
      isFetching: false,
      isSuccess: true,
      refetch,
    },
    isLive: true,
    isSynced: true,
    isAcquiredRequestCurrent: true,
    isSyncing: false,
  };
}

const startingRecords = Array.from({ length: rowCount }, (_, index) => install(recordAt(index)));
witnesses.publish('1', members);
let records = startingRecords;
let snapshot = collectionOf(records);
let pulse = 0;
const readCollection = () => snapshot;

export function publishPatch() {
  // Amend the selected tail Pod and one unmounted Pod; preserve keys, incarnations, and untouched record objects.
  pulse += 1;
  const indices = [(pulse * 97) % (rowCount - 100), rowCount - 1];
  const sourceRevision = String(pulse + 1);
  const recordsNext = records.slice();
  for (const index of indices) {
    const previous = records[index]!;
    const original = templates[index % templates.length]!;
    recordsNext[index] = install({
      ...previous,
      record: {
        ...previous.record,
        sourceRevision,
        body: {
          ...original,
          metadata: {
            ...original.metadata,
            name: nameOf(index),
            namespace: namespaceOf(index),
            uid: previous.record.reference.incarnation,
            resourceVersion: sourceRevision,
          },
          status: {
            ...original.status,
            phase: 'Running',
            containerStatuses: [
              { name: 'app', ready: true, restartCount: pulse, state: { running: {} } },
            ],
          },
        },
      },
    });
  }
  witnesses.publish('1', members);
  records = recordsNext;
  snapshot = collectionOf(records);
  for (const listener of listeners) listener();
  return { indices, sourceRevision, tailRestarts: pulse };
}
