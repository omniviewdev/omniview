import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const transport = vi.hoisted(() => ({ call: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  Create: { Any: (value: unknown) => value, Nullable: (fn: unknown) => fn, Map: (_key: unknown, fn: unknown) => fn, Array: (fn: unknown) => fn },
}));
import * as client from './graph-query-client';
import { Resource as GeneratedResource } from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/graphquery/models';
import type {
  GraphActionRun,
  GraphActionRunsResult,
  GraphHistoryCatalog,
  GraphHistoryCoverage,
  GraphHistoryCoverageResult,
  GraphHistoryEdge,
  GraphHistoryInfo,
  GraphHistoryMatch,
  GraphHistoryMatches,
  GraphHistoryNeighbourhood,
  GraphHistoryNode,
  GraphHistoryNodeChange,
  GraphHistoryPopulation,
  GraphHistoryResource,
  GraphHistoryVersion,
  GraphHistoryVersions,
} from './graph-history';

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphQueryService';

// What the hub answers a window, as the files of the hub's own tests pin it. The runtime reads them as the hand-written types that a plugin takes as its contract
// until `ctx.graph` replaces them, so that a field the hub renames or drops fails here, and not in a plugin.
const golden = (name: string): Record<string, unknown> => JSON.parse(readFileSync(resolve(__dirname, '../../../../../backend/pkg/graphquery/testdata', name), 'utf8')) as Record<string, unknown>;

/** The keys a hand-written type declares: each list is checked against the type, so that it names no key the type lacks. */
const keysOf = <T,>(...keys: ReadonlyArray<keyof T & string>): readonly string[] => keys;

/** The answer has every key the hand-written type requires and no key it does not know, but the ones the hub adds to it. */
function readsAs(value: unknown, required: readonly string[], optional: readonly string[] = [], additive: readonly string[] = []): void {
  expect(typeof value).toBe('object');
  const keys = Object.keys(value as object);
  expect(keys.filter((key) => !required.includes(key))).toEqual(expect.arrayContaining([]));
  for (const key of required) {
    expect(keys, `a key the contract requires: ${key}`).toContain(key);
  }
  const unknown = keys.filter((key) => !required.includes(key) && !optional.includes(key) && !additive.includes(key));
  expect(unknown, 'a key the contract does not have, and the hub does not say it adds').toEqual([]);
}

const resourceKeys = keysOf<GraphHistoryResource>('pluginID', 'route', 'reference', 'addressKey');
const populationKeys = keysOf<GraphHistoryPopulation>('type', 'scope');
const coverageKeys = keysOf<GraphHistoryCoverage>('partial', 'unobserved', 'unobservedTotal', 'historyStart', 'beforeHistoryStart', 'skipped');

function readsAsCoverage(coverage: unknown): void {
  readsAs(coverage, coverageKeys);
  for (const population of (coverage as { unobserved: unknown[] }).unobserved) {
    readsAs(population, populationKeys, [], ['connection']);
  }
}

describe('what a window is sent', () => {
  it('reads the neighbourhood as the hand-written type', () => {
    const answer = golden('neighbourhood.json');
    readsAs(answer, keysOf<GraphHistoryNeighbourhood>('nodes', 'edges', 'coverage', 'truncation'), ['settled'], ['next']);
    readsAsCoverage(answer.coverage);
    for (const node of answer.nodes as unknown[]) {
      readsAs(node, keysOf<GraphHistoryNode>('resource', 'depth', 'state', 'unresolved'));
      readsAs((node as { resource: unknown }).resource, resourceKeys, [], ['part']);
    }
    for (const edge of answer.edges as unknown[]) {
      readsAs(edge, keysOf<GraphHistoryEdge>('source', 'target', 'type', 'label', 'from', 'to'), [], ['sense', 'origin', 'via']);
    }
  });

  it('reads the history, the changes, the find, the coverage and the catalog as the hand-written types', () => {
    const history = golden('history.json');
    readsAs(history, keysOf<GraphHistoryVersions>('versions', 'next', 'coverage', 'truncation'), ['settled']);
    readsAsCoverage(history.coverage);
    for (const version of history.versions as unknown[]) {
      readsAs(version, keysOf<GraphHistoryVersion>('from', 'fromGap', 'to', 'toGap', 'incarnation', 'labels', 'withheldLabels', 'attributes', 'endReason', 'sourceRevision', 'eventTime', 'endEventTime'));
    }
    const found = golden('find.json');
    readsAs(found, keysOf<GraphHistoryMatches>('matches', 'next', 'coverage', 'truncation'), ['settled']);
    for (const match of found.matches as unknown[]) {
      readsAs(match, keysOf<GraphHistoryMatch>('resource', 'state', 'removed', 'removedAt', 'removedGap'));
      readsAs((match as { resource: unknown }).resource, resourceKeys, [], ['part']);
    }
    const changes = golden('changes.json');
    readsAs(changes, ['nodes', 'edges', 'next', 'coverage', 'truncation'], ['settled']);
    for (const change of changes.nodes as unknown[]) {
      readsAs(change, keysOf<GraphHistoryNodeChange>('kind', 'at', 'atGap', 'resource'));
    }
    const coverage = golden('coverage.json');
    readsAs(coverage, keysOf<GraphHistoryCoverageResult>('populations', 'coverage', 'truncation'), ['settled'], ['next']);
    for (const covered of coverage.populations as unknown[]) {
      readsAs((covered as { population: unknown }).population, populationKeys, [], ['connection']);
    }
    readsAs(golden('catalog.json'), keysOf<GraphHistoryCatalog>('types', 'relationships', 'labelKeys', 'coverage', 'truncation'), ['settled'], ['next']);
  });

  it('reads the info and the action runs as the hand-written types', () => {
    readsAs(golden('info.json'), keysOf<GraphHistoryInfo>('available', 'usage', 'size', 'historyStart', 'settings', 'neighbourhoodDepth', 'skipped'), ['reason', 'version', 'promptness', 'recording']);
    const runs = golden('actionRuns.json');
    readsAs(runs, keysOf<GraphActionRunsResult>('runs', 'next', 'skipped'), keysOf<GraphActionRunsResult>('trimmed'));
    for (const run of runs.runs as unknown[]) {
      readsAs(run, keysOf<GraphActionRun>('runID', 'actionID', 'actorKind', 'sessionLabel', 'started', 'finished', 'outcome', 'role', 'disposition', 'incomplete'), keysOf<GraphActionRun>('origin'), ['paramsHash']);
    }
  });

  it('names no environment: the envelope says its connections, and its version is 2', () => {
    const statement = golden('statement.json');
    expect(statement.envelopeVersion).toBe(2);
    expect(statement.skipped).toEqual([]);
    expect(JSON.stringify(statement)).not.toMatch(/"env"/);
  });

  it('reads a resource through its generated model unchanged', () => {
    const fixture = JSON.parse(readFileSync(resolve(__dirname, '../../../../../backend/pkg/graphquery/testdata/resource.json'), 'utf8')) as Record<string, unknown>;
    const model = GeneratedResource.createFrom(fixture);
    expect(JSON.parse(JSON.stringify(model))).toEqual(fixture);
  });
});

describe('the calls of the graph query service', () => {
  beforeEach(() => {
    transport.call.mockReset();
    transport.call.mockResolvedValue(undefined);
  });

  it('calls the service by name, each read with its request and a subscription with its identifier', async () => {
    const request = { target: { pluginID: 'p', route: { connection: 'c' } } };
    await client.Info({ pluginID: 'p', route: { connection: 'c' } });
    await client.History(request);
    await client.actionRuns(request);
    await client.Neighbourhood(request);
    await client.Find({ ...request, type: 't' });
    await client.Changes(request);
    await client.Coverage(request);
    await client.Statement({ ...request, text: 'MATCH (n) RETURN n' });
    await client.Catalog(request);
    await client.Subscribe({ data: false, load: 'a', replaces: '' });
    await client.Unsubscribe('id');
    expect(transport.call.mock.calls.map(([name]) => name)).toEqual(
      ['Info', 'History', 'ActionRuns', 'Neighbourhood', 'Find', 'Changes', 'Coverage', 'Statement', 'Catalog', 'Subscribe', 'Unsubscribe'].map((method) => `${service}.${method}`),
    );
    expect(transport.call.mock.calls[10]?.[1]).toBe('id');
  });
});
