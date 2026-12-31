import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const transport = vi.hoisted(() => ({ call: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  Create: {
    Any: (value: unknown) => value,
    Nullable: (fn: unknown) => fn,
    Map: (_key: unknown, fn: unknown) => fn,
    Array: (fn: unknown) => fn,
  },
}));
import * as client from './graph-query-client';
import { Resource as GeneratedResource } from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/graphquery/models';
import type {
  GraphActionRun,
  GraphActionRunsResult,
  GraphAttributeCount,
  GraphCatalogResult,
  GraphChangeRun,
  GraphChanges,
  GraphCount,
  GraphCountRow,
  GraphCounts,
  GraphCoverage,
  GraphCoverageResult,
  GraphDependents,
  GraphEdge,
  GraphEdgeChange,
  GraphExplanation,
  GraphHistoryInfo,
  GraphKeyKind,
  GraphKeyReason,
  GraphLeftOut,
  GraphLinked,
  GraphLinkedRoot,
  GraphMatch,
  GraphMatches,
  GraphNeighbourhood,
  GraphNode,
  GraphNodeChange,
  GraphPath,
  GraphPopulation,
  GraphRelationshipCount,
  GraphResource,
  GraphStatementBudget,
  GraphStatementCost,
  GraphStatementResult,
  GraphVersion,
  GraphHistoryResult,
  GraphVia,
  GraphViaKey,
  GraphWatchDelta,
  GraphWatchEdgeChange,
  GraphWatchKeyChange,
  GraphWatchNudge,
  GraphWatchRunChange,
  GraphWatchRunLink,
} from './graph-history';

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphQueryService';

// What the hub answers a window, as the files of the hub's own tests pin it. The runtime reads them as the hand-written types of the hub's model (`graph-history.ts`), so that a field the hub renames or drops fails here,
// and not in a page. (`src/graph/model.test.ts` checks the same types against the classes that the hub's model generates.)
const golden = (name: string): Record<string, unknown> =>
  JSON.parse(
    readFileSync(
      resolve(__dirname, '../../../../../backend/pkg/graphquery/testdata', name),
      'utf8',
    ),
  ) as Record<string, unknown>;

/** The list a key of an answer holds, empty for what is not one. */
const listOf = (value: unknown): unknown[] => (Array.isArray(value) ? value : []);

/** The member of an answer's object, undefined for what is not one: the checks of the keys say which a golden holds. */
const memberOf = (value: unknown, key: string): unknown =>
  typeof value === 'object' && value !== null
    ? Object.entries(value).find(([name]) => name === key)?.[1]
    : undefined;

/** The keys a hand-written type declares: each list is checked against the type, so that it names no key the type lacks. */
const keysOf = <T>(...keys: ReadonlyArray<keyof T & string>): readonly string[] => keys;

/** The answer has every key the hand-written type requires and no key it does not know, but the ones the hub adds to it. */
function readsAs(
  value: unknown,
  required: readonly string[],
  optional: readonly string[] = [],
  additive: readonly string[] = [],
): void {
  expect(typeof value).toBe('object');
  const keys = Object.keys(value as object);
  expect(keys.filter((key) => !required.includes(key))).toEqual(expect.arrayContaining([]));
  for (const key of required) {
    expect(keys, `a key the contract requires: ${key}`).toContain(key);
  }
  const unknown = keys.filter(
    (key) => !required.includes(key) && !optional.includes(key) && !additive.includes(key),
  );
  expect(unknown, 'a key the contract does not have, and the hub does not say it adds').toEqual([]);
}

const resourceKeys = keysOf<GraphResource>('pluginID', 'route', 'reference', 'addressKey');
const populationKeys = keysOf<GraphPopulation>('type', 'scope');
const coverageKeys = keysOf<GraphCoverage>(
  'partial',
  'unobserved',
  'unobservedTotal',
  'historyStart',
  'beforeHistoryStart',
  'skipped',
);
// A neighbourhood can also report unread types and the coverage of its links.
const coverageOptional = keysOf<GraphCoverage>(
  'unread',
  'indexing',
  'indexingTotal',
  'listed',
  'keysLeft',
  'dangling',
  'left',
  'historyOff',
);

function readsAsCoverage(coverage: unknown): void {
  readsAs(coverage, coverageKeys, coverageOptional);
  for (const population of (coverage as { unobserved: unknown[] }).unobserved) {
    readsAs(population, populationKeys, [], ['connection']);
  }
}

describe('what a window is sent', () => {
  it('reads the neighbourhood as the hand-written type', () => {
    const answer = golden('neighbourhood.json');
    readsAs(
      answer,
      keysOf<GraphNeighbourhood>('nodes', 'edges', 'coverage', 'truncation'),
      ['settled'],
      ['next'],
    );
    readsAsCoverage(answer.coverage);
    for (const node of answer.nodes as unknown[]) {
      readsAs(node, keysOf<GraphNode>('resource', 'depth', 'state', 'unresolved'));
      readsAs((node as { resource: unknown }).resource, resourceKeys, [], ['part']);
    }
    for (const edge of answer.edges as unknown[]) {
      readsAs(
        edge,
        keysOf<GraphEdge>('source', 'target', 'type', 'label', 'from', 'to'),
        keysOf<GraphEdge>('sense', 'origin', 'via'),
      );
    }
  });

  it('reads the neighbourhood and the path whose edges hold attributes as the hand-written type', () => {
    for (const name of ['neighbourhoodEdgeAttributes.json', 'pathEdgeAttributes.json']) {
      const answer = golden(name);
      if (name.startsWith('path')) {
        readsAs(
          answer,
          keysOf<GraphPath>('found', 'nodes', 'edges', 'coverage', 'truncation'),
          keysOf<GraphPath>('settled'),
          ['next'],
        );
      } else {
        readsAs(
          answer,
          keysOf<GraphNeighbourhood>('nodes', 'edges', 'coverage', 'truncation'),
          ['settled'],
          ['next'],
        );
      }
      const edges = answer.edges as Array<{ type: string; attributes?: unknown }>;
      for (const edge of edges) {
        readsAs(
          edge,
          keysOf<GraphEdge>('source', 'target', 'type', 'label', 'from', 'to'),
          keysOf<GraphEdge>('sense', 'origin', 'via', 'attributes'),
        );
      }
      const held = edges.filter((edge) => edge.attributes !== undefined);
      expect(
        held,
        'an edge that was recorded with none holds none, and never an empty object',
      ).toHaveLength(1);
      expect(held[0]).toMatchObject({ type: 'runs_on', attributes: { mode: 'direct', weight: 3 } });
    }
  });

  it('reads the neighbourhood that follows links as the hand-written type', () => {
    const answer = golden('neighbourhoodLinks.json');
    readsAs(
      answer,
      keysOf<GraphNeighbourhood>('nodes', 'edges', 'coverage', 'truncation'),
      keysOf<GraphNeighbourhood>('linkCuts', 'settled'),
      ['next'],
    );
    readsAsCoverage(answer.coverage);
    expect(answer.coverage).not.toHaveProperty('linksUnwatched');
    const nodes = answer.nodes as Array<{ resource: unknown; stub?: unknown }>;
    for (const node of nodes) {
      readsAs(
        node,
        keysOf<GraphNode>('resource', 'depth', 'state', 'unresolved'),
        keysOf<GraphNode>('stub'),
      );
    }
    const stubs = nodes.filter((node) => node.stub !== undefined);
    expect(stubs, 'a link to what the caller may not read is a stub').toHaveLength(1);
    readsAs(stubs[0].stub, keysOf<NonNullable<GraphNode['stub']>>('plugin', 'type'));
    expect(
      JSON.stringify(stubs[0]),
      'a stub names the plugin and the type and no resource',
    ).not.toContain('reference');
    const edges = answer.edges as Array<{ origin: string; via?: unknown }>;
    for (const edge of edges) {
      readsAs(
        edge,
        keysOf<GraphEdge>('source', 'target', 'type', 'label', 'from', 'to'),
        keysOf<GraphEdge>('sense', 'origin', 'via', 'conflict'),
      );
      expect(edge.origin).toBe('keys');
      readsAs(
        edge.via,
        keysOf<NonNullable<GraphEdge['via']>>('kind', 'value', 'rule', 'strength'),
        keysOf<NonNullable<GraphEdge['via']>>('with'),
      );
    }
  });

  it('reads the path, the explanation and the find that follow links as the hand-written types', () => {
    const path = golden('pathLinks.json');
    readsAs(
      path,
      keysOf<GraphPath>('found', 'nodes', 'edges', 'coverage', 'truncation'),
      keysOf<GraphPath>('settled'),
      ['next'],
    );
    readsAsCoverage(path.coverage);
    const chain = listOf(path.edges) as Array<{ origin: string; via?: unknown }>;
    expect(chain, 'a path crosses a link as it crosses an edge').toHaveLength(1);
    expect(chain[0].origin).toBe('keys');
    readsAs(
      chain[0].via,
      keysOf<NonNullable<GraphEdge['via']>>('kind', 'value', 'rule', 'strength'),
      keysOf<NonNullable<GraphEdge['via']>>('with'),
    );

    const explained = ['explainLinks.json', 'explainKeys.json'].map((name) => golden(name));
    for (const answer of explained) {
      readsAs(
        answer,
        keysOf<GraphExplanation>('related', 'nodes', 'edges', 'coverage', 'truncation'),
        keysOf<GraphExplanation>('reason', 'keys', 'settled'),
        ['next'],
      );
      for (const reason of listOf(answer.keys)) {
        readsAs(
          reason,
          keysOf<GraphKeyReason>('reason'),
          keysOf<GraphKeyReason>('end', 'kind', 'rule', 'strength', 'value'),
        );
      }
    }
    expect(
      listOf(explained[0]?.keys),
      'two resources that a rule joined say the key, the rule and its strength',
    ).toEqual([
      {
        reason: 'matched',
        kind: 'acme.serial',
        rule: 'uses a serial',
        strength: 'strong',
        value: 'sn-0001',
      },
    ]);
    expect(listOf(explained[1]?.keys), 'two resources that no key links say why').toEqual([
      { reason: 'noKey', end: 'to' },
    ]);
    expect(
      golden('explain.json'),
      'an explanation that follows no link says nothing of keys',
    ).not.toHaveProperty('keys');

    const found = golden('findIdentifier.json');
    readsAs(found, keysOf<GraphMatches>('matches', 'next', 'coverage', 'truncation'), ['settled']);
    expect(
      listOf(found.matches),
      'the holder of the identifier, of another connection than the one the request names',
    ).toHaveLength(1);
  });

  it('reads the changes that follow links as the hand-written type', () => {
    // The file is what the hub answers and the type is what is under test: `readsAs` holds the keys of the one to the other, and the cast lets the test read the members it looks into.
    const answer = golden('changesLinks.json') as unknown as GraphChanges;
    readsAs(
      answer,
      keysOf<GraphChanges>('nodes', 'edges', 'next', 'coverage', 'truncation'),
      keysOf<GraphChanges>('settled', 'runs', 'runTruncation'),
    );
    expect(answer).not.toHaveProperty('runs');
    readsAsCoverage(answer.coverage);
    expect(
      answer.coverage.left,
      'a type that is live only has no history, and the coverage names it',
    ).toHaveLength(1);
    readsAs(answer.coverage.left?.[0], keysOf<GraphLeftOut>('plugin', 'connection', 'type'));
    for (const change of answer.nodes) {
      readsAs(
        change,
        keysOf<GraphNodeChange>('kind', 'at', 'atGap', 'resource'),
        keysOf<GraphNodeChange>('depth'),
      );
      expect(change).toHaveProperty('depth');
    }
    expect(answer.edges, 'a link opens in the window as an edge does').toHaveLength(3);
    for (const edge of answer.edges) {
      readsAs(
        edge,
        keysOf<GraphEdgeChange>('kind', 'at', 'atGap', 'source', 'target', 'type', 'label'),
        keysOf<GraphEdgeChange>('sense', 'origin', 'via', 'depth'),
      );
      expect(edge).toHaveProperty('depth');
      readsAs(edge.source, resourceKeys, [], ['part']);
      readsAs(edge.target, resourceKeys, [], ['part']);
      expect(edge.origin).toBe('keys');
      readsAs(
        edge.via,
        keysOf<GraphVia>('kind', 'value', 'rule', 'strength'),
        keysOf<GraphVia>('with'),
      );
      expect(edge.via?.value, 'a change says what made a link and never the value of the key').toBe(
        '',
      );
    }
    const paired = answer.edges.filter((edge) => edge.via?.with !== undefined);
    expect(paired, 'a link of a pair tells the kind of its second key').toHaveLength(1);
    readsAs(paired[0].via?.with, keysOf<GraphViaKey>('kind', 'value'));
    expect(paired[0].via?.with?.value).toBe('');
  });

  it('reads the key kinds of the catalog as the hand-written type', () => {
    // As for the changes: the file is read as the type that `readsAs` holds its keys to.
    const answer = golden('catalogKeyKinds.json') as unknown as GraphCatalogResult;
    readsAs(
      answer,
      keysOf<GraphCatalogResult>('types', 'relationships', 'labelKeys', 'coverage', 'truncation'),
      keysOf<GraphCatalogResult>('keyKinds', 'settled'),
      ['next'],
    );
    readsAsCoverage(answer.coverage);
    expect(
      answer.keyKinds?.map((kind) => kind.name),
      'the kinds of the connections the caller reads, sorted by name',
    ).toEqual(['acme.host', 'acme.secret', 'acme.serial']);
    for (const kind of answer.keyKinds ?? []) {
      readsAs(kind, keysOf<GraphKeyKind>('name', 'cardinality', 'strength', 'sensitive'));
    }
    expect(
      golden('catalog.json'),
      'a host that follows no link tells of no kind, and the member is absent',
    ).not.toHaveProperty('keyKinds');
  });

  it('reads the history, the changes, the find, the coverage and the catalog as the hand-written types', () => {
    const history = golden('history.json');
    readsAs(history, keysOf<GraphHistoryResult>('versions', 'next', 'coverage', 'truncation'), [
      'settled',
    ]);
    readsAsCoverage(history.coverage);
    for (const version of history.versions as unknown[]) {
      readsAs(
        version,
        keysOf<GraphVersion>(
          'from',
          'fromGap',
          'to',
          'toGap',
          'incarnation',
          'labels',
          'withheldLabels',
          'attributes',
          'endReason',
          'sourceRevision',
          'eventTime',
          'endEventTime',
        ),
      );
    }
    const found = golden('find.json');
    readsAs(found, keysOf<GraphMatches>('matches', 'next', 'coverage', 'truncation'), ['settled']);
    for (const match of found.matches as unknown[]) {
      readsAs(match, keysOf<GraphMatch>('resource', 'state', 'removed', 'removedAt', 'removedGap'));
      readsAs((match as { resource: unknown }).resource, resourceKeys, [], ['part']);
    }
    for (const name of ['changes.json', 'changesPopulations.json']) {
      const changes = golden(name);
      readsAs(
        changes,
        ['nodes', 'edges', 'next', 'coverage', 'truncation'],
        ['settled', 'runs', 'runTruncation'],
      );
      for (const change of changes.nodes as unknown[]) {
        readsAs(
          change,
          keysOf<GraphNodeChange>('kind', 'at', 'atGap', 'resource'),
          keysOf<GraphNodeChange>('depth'),
        );
        expect(
          change,
          'the host always says how far a change is from the resource of the read',
        ).toHaveProperty('depth');
      }
      for (const change of changes.edges as unknown[]) {
        readsAs(
          change,
          keysOf<GraphEdgeChange>('kind', 'at', 'atGap', 'source', 'target', 'type', 'label'),
          keysOf<GraphEdgeChange>('sense', 'origin', 'via', 'depth'),
        );
        expect(change).toHaveProperty('depth');
      }
      for (const run of listOf(changes.runs)) {
        readsAs(run, [
          ...keysOf<GraphChangeRun>(
            'runID',
            'actionID',
            'actorKind',
            'sessionLabel',
            'started',
            'finished',
            'outcome',
            'incomplete',
            'links',
            'at',
          ),
        ]);
        for (const link of listOf(memberOf(run, 'links'))) {
          readsAs(link, keysOf<GraphWatchRunLink>('resource', 'role', 'disposition'));
        }
      }
      expect(
        listOf(changes.runs).length,
        'the runs of the window ride beside its changes',
      ).toBeGreaterThan(0);
    }
    const coverage = golden('coverage.json');
    readsAs(
      coverage,
      keysOf<GraphCoverageResult>('populations', 'coverage', 'truncation'),
      ['settled'],
      ['next'],
    );
    for (const covered of coverage.populations as unknown[]) {
      readsAs((covered as { population: unknown }).population, populationKeys, [], ['connection']);
    }
    readsAs(
      golden('catalog.json'),
      keysOf<GraphCatalogResult>('types', 'relationships', 'labelKeys', 'coverage', 'truncation'),
      keysOf<GraphCatalogResult>('keyKinds', 'settled'),
      ['next'],
    );
  });

  it('reads a path, an explanation, a diff and the finds by labels and by name as the hand-written types', () => {
    const resources = (nodes: unknown[]): void => {
      for (const node of nodes) {
        readsAs(node, keysOf<GraphNode>('resource', 'depth', 'state', 'unresolved'));
        if (typeof node === 'object' && node !== null && 'resource' in node) {
          readsAs(node.resource, resourceKeys, [], ['part']);
        }
      }
    };
    const edgesOf = (edges: unknown[]): void => {
      for (const edge of edges) {
        readsAs(
          edge,
          keysOf<GraphEdge>('source', 'target', 'type', 'label', 'from', 'to'),
          keysOf<GraphEdge>('sense', 'origin', 'via'),
        );
      }
    };

    const path = golden('path.json');
    readsAs(
      path,
      keysOf<GraphPath>('found', 'nodes', 'edges', 'coverage', 'truncation'),
      keysOf<GraphPath>('settled'),
      ['next'],
    );
    readsAsCoverage(path.coverage);
    expect(path.found).toBe(true);
    expect(listOf(path.edges)).toHaveLength(listOf(path.nodes).length - 1);
    resources(listOf(path.nodes));
    edgesOf(listOf(path.edges));

    const related = golden('explain.json');
    readsAs(
      related,
      keysOf<GraphExplanation>('related', 'nodes', 'edges', 'coverage', 'truncation'),
      keysOf<GraphExplanation>('reason', 'settled'),
      ['next'],
    );
    expect(related.related).toBe(true);
    expect(related, 'two resources that are related name no reason').not.toHaveProperty('reason');
    resources(listOf(related.nodes));
    edgesOf(listOf(related.edges));

    const outOfReach = golden('explainOutOfReach.json');
    readsAs(
      outOfReach,
      keysOf<GraphExplanation>('related', 'nodes', 'edges', 'coverage', 'truncation'),
      keysOf<GraphExplanation>('reason', 'settled'),
      ['next'],
    );
    readsAsCoverage(outOfReach.coverage);
    expect(outOfReach).toMatchObject({
      related: false,
      reason: 'outOfReach',
      nodes: [],
      edges: [],
    });
    expect(
      outOfReach,
      'a resource that is out of reach is told as one that was never recorded: nothing of what the history knows',
    ).not.toHaveProperty('settled');

    const diff = golden('diff.json');
    readsAs(
      diff,
      keysOf<GraphChanges>('nodes', 'edges', 'next', 'coverage', 'truncation'),
      keysOf<GraphChanges>('settled', 'runs', 'runTruncation'),
    );
    expect(diff.next, 'a diff has no page after it').toBe('');
    expect(
      listOf(diff.runs),
      'a diff carries the runs recorded between its two instants',
    ).not.toEqual([]);
    for (const run of listOf(diff.runs)) {
      readsAs(run, [
        ...keysOf<GraphChangeRun>(
          'runID',
          'actionID',
          'actorKind',
          'sessionLabel',
          'started',
          'finished',
          'outcome',
          'incomplete',
          'links',
          'at',
        ),
      ]);
    }
    for (const change of listOf(diff.nodes)) {
      readsAs(
        change,
        keysOf<GraphNodeChange>('kind', 'at', 'atGap', 'resource'),
        keysOf<GraphNodeChange>('depth'),
      );
      expect(change).toHaveProperty('depth');
    }

    for (const name of ['findFiltered.json', 'findNamed.json']) {
      const found = golden(name);
      readsAs(found, keysOf<GraphMatches>('matches', 'next', 'coverage', 'truncation'), [
        'settled',
      ]);
      expect(listOf(found.matches), name).not.toEqual([]);
      for (const match of listOf(found.matches)) {
        readsAs(
          match,
          keysOf<GraphMatch>('resource', 'state', 'removed', 'removedAt', 'removedGap'),
        );
      }
    }
  });

  it('reads the statement, with its cost and the budget of its caller, as the hand-written types', () => {
    const statement = golden('statement.json');
    readsAs(
      statement,
      keysOf<GraphStatementResult>('envelopeVersion', 'envelope', 'diagnostic', 'skipped'),
      keysOf<GraphStatementResult>('settled', 'cost', 'budget'),
    );
    readsAs(statement.cost, keysOf<GraphStatementCost>('rounds', 'operations', 'anchors', 'rows'));
    readsAs(
      statement.budget,
      keysOf<GraphStatementBudget>('unbounded', 'rounds', 'operations', 'anchors', 'rows'),
    );
    expect(
      statement.budget,
      'the golden is the answer to the own window of the person, which no budget of the hub bounds',
    ).toHaveProperty('unbounded', true);
  });

  it('reads the counts, the facts, the linked read and the dependents as the hand-written types', () => {
    const counted = golden('neighbourhoodCounts.json');
    readsAs(
      counted,
      keysOf<GraphNeighbourhood>('nodes', 'edges', 'counts', 'coverage', 'truncation'),
      ['settled'],
      ['next'],
    );
    for (const node of counted.nodes as unknown[]) {
      readsAs(node, keysOf<GraphNode>('resource', 'depth', 'state', 'unresolved', 'attributes'));
    }
    const counts = counted.counts as GraphCounts;
    readsAs(
      counts,
      keysOf<GraphCounts>('total', 'byRelationship'),
      keysOf<GraphCounts>('byAttribute', 'reason'),
    );
    readsAs(counts.total, keysOf<GraphCount>('n', 'atLeast'));
    for (const group of counts.byRelationship) {
      readsAs(
        group,
        keysOf<GraphRelationshipCount>('relationship', 'sense', 'direction', 'type', 'count'),
      );
      readsAs(group.count, keysOf<GraphCount>('n', 'atLeast'));
    }
    for (const group of counts.byAttribute ?? []) {
      readsAs(group, keysOf<GraphAttributeCount>('count'), keysOf<GraphAttributeCount>('value'));
    }
    expect(
      counts.byAttribute?.some((group) => !('value' in group)),
      'the resources that hold no such fact are counted in an entry of their own, without a value',
    ).toBe(true);
    expect(
      golden('neighbourhood.json'),
      'an answer that was not asked to count has no counts',
    ).not.toHaveProperty('counts');

    const rows = golden('findCounts.json');
    readsAs(rows, keysOf<GraphMatches>('matches', 'next', 'coverage', 'truncation', 'counts'), [
      'settled',
    ]);
    expect(rows.matches).toEqual([]);
    const countRows = rows.counts as GraphCountRow[];
    for (const row of countRows) {
      readsAs(
        row,
        keysOf<GraphCountRow>('plugin', 'connection', 'type'),
        keysOf<GraphCountRow>('count', 'reason'),
      );
    }
    expect(
      countRows.filter((row) => row.reason !== undefined).every((row) => row.count === undefined),
      'a type that the connection cannot list is not counted as zero: its row says why and holds no count',
    ).toBe(true);
    expect(countRows.map((row) => row.reason)).toContain('neverRecorded');

    const versions = golden('historyCount.json');
    readsAs(
      versions,
      keysOf<GraphHistoryResult>('versions', 'next', 'coverage', 'truncation', 'count'),
      ['settled'],
    );
    expect(versions.versions, 'a count has no versions, and the list is an array').toEqual([]);

    const linked = golden('linked.json');
    readsAs(linked, keysOf<GraphLinked>('roots', 'coverage', 'truncation'), ['settled'], ['next']);
    readsAsCoverage(linked.coverage);
    for (const root of linked.roots as GraphLinkedRoot[]) {
      readsAs(root, keysOf<GraphLinkedRoot>('found', 'nodes', 'edges', 'count'));
      for (const node of root.nodes) {
        readsAs(node, keysOf<GraphNode>('resource', 'depth', 'state', 'unresolved', 'attributes'));
      }
      for (const edge of root.edges) {
        readsAs(
          edge,
          keysOf<GraphEdge>('source', 'target', 'type', 'label', 'from', 'to'),
          keysOf<GraphEdge>('sense', 'origin', 'via'),
        );
      }
    }
    expect(
      (linked.roots as GraphLinkedRoot[]).map((root) => root.found),
      'a root that was never recorded and one the caller may not read are answered alike',
    ).toEqual([true, true, true, true, false, false]);

    const dependents = golden('dependents.json');
    readsAs(
      dependents,
      keysOf<GraphDependents>('total', 'byType', 'coverage', 'truncation'),
      ['settled', 'reason'],
      ['next'],
    );
  });

  it('reads the info and the action runs as the hand-written types', () => {
    readsAs(
      golden('info.json'),
      keysOf<GraphHistoryInfo>(
        'available',
        'usage',
        'size',
        'historyStart',
        'settings',
        'neighbourhoodDepth',
        'skipped',
      ),
      ['reason', 'version', 'promptness', 'recording'],
    );
    const runs = golden('actionRuns.json');
    readsAs(
      runs,
      keysOf<GraphActionRunsResult>('runs', 'next', 'skipped'),
      keysOf<GraphActionRunsResult>('trimmed'),
    );
    for (const run of runs.runs as unknown[]) {
      readsAs(
        run,
        keysOf<GraphActionRun>(
          'runID',
          'actionID',
          'actorKind',
          'sessionLabel',
          'started',
          'finished',
          'outcome',
          'role',
          'disposition',
          'incomplete',
        ),
        keysOf<GraphActionRun>('origin'),
      );
    }
    const populationRuns = golden('actionRunsPopulations.json');
    readsAs(
      populationRuns,
      keysOf<GraphActionRunsResult>('runs', 'next', 'skipped'),
      keysOf<GraphActionRunsResult>('trimmed', 'settled', 'truncation'),
    );
    for (const run of listOf(populationRuns.runs)) {
      readsAs(
        run,
        keysOf<GraphActionRun>(
          'runID',
          'actionID',
          'actorKind',
          'sessionLabel',
          'started',
          'finished',
          'outcome',
          'role',
          'disposition',
          'incomplete',
          'links',
        ),
        keysOf<GraphActionRun>('origin'),
      );
      expect(
        memberOf(run, 'role'),
        'the role of a run of populations is told by each of its links',
      ).toBe('');
    }
  });

  it('reads a watch, its delta and its nudge as the hand-written types', () => {
    const delta = golden('watchDelta.json');
    readsAs(
      delta,
      keysOf<GraphWatchDelta>(
        'cursor',
        'more',
        'coverage',
        'truncation',
        'nodes',
        'edges',
        'keys',
        'runs',
        'state',
      ),
      ['settled', 'reset'],
    );
    readsAsCoverage(delta.coverage);
    for (const change of listOf(delta.nodes)) {
      readsAs(
        change,
        keysOf<GraphNodeChange>('kind', 'at', 'atGap', 'resource'),
        keysOf<GraphNodeChange>('depth'),
      );
      expect(change, 'a feed has no root, and its changes are at zero').toMatchObject({ depth: 0 });
    }
    for (const change of listOf(delta.edges)) {
      readsAs(
        change,
        keysOf<GraphWatchEdgeChange>(
          'kind',
          'at',
          'atGap',
          'source',
          'target',
          'type',
          'label',
          'sense',
          'origin',
        ),
        keysOf<GraphWatchEdgeChange>('via', 'depth'),
      );
      expect(change).toMatchObject({ origin: 'keys', depth: 0 });
    }
    for (const change of listOf(delta.keys)) {
      readsAs(
        change,
        keysOf<GraphWatchKeyChange>('kind', 'at', 'atGap', 'resource', 'keyKind', 'relationship'),
      );
    }
    for (const run of listOf(delta.runs)) {
      readsAs(
        run,
        keysOf<GraphWatchRunChange>(
          'runID',
          'actionID',
          'actorKind',
          'sessionLabel',
          'started',
          'finished',
          'outcome',
          'incomplete',
          'links',
        ),
      );
    }
    const links = listOf(delta.runs).flatMap((run) =>
      typeof run === 'object' && run !== null && 'links' in run ? listOf(run.links) : [],
    );
    expect(links).not.toEqual([]);
    for (const link of links) {
      readsAs(link, keysOf<GraphWatchRunLink>('resource', 'role', 'disposition'));
    }
    readsAs(delta.reset, ['cause', 'connections']);
    readsAs(delta.state, ['recording', 'record']);
    readsAs(
      golden('watchNudge.json'),
      [],
      keysOf<GraphWatchNudge>('token', 'data', 'recording', 'record', 'ended'),
    );
    expect(
      Object.keys(golden('watchNudgeBare.json')),
      'the nudge that reaches every page has no token and no flag',
    ).toEqual([]);
  });

  it('names no environment: the envelope says its connections, and its version is 3', () => {
    const statement = golden('statement.json');
    expect(statement.envelopeVersion).toBe(3);
    expect(statement.skipped).toEqual([]);
    expect(JSON.stringify(statement)).not.toMatch(/"env"/);
  });

  it('reads a resource through its generated model unchanged', () => {
    const fixture = JSON.parse(
      readFileSync(
        resolve(__dirname, '../../../../../backend/pkg/graphquery/testdata/resource.json'),
        'utf8',
      ),
    ) as Record<string, unknown>;
    const model = GeneratedResource.createFrom(fixture);
    expect(JSON.parse(JSON.stringify(model))).toEqual(fixture);
  });
});

describe('the calls of the graph query service', () => {
  beforeEach(() => {
    transport.call.mockReset();
    transport.call.mockResolvedValue(undefined);
  });

  it('calls the service by name, each read with its request', async () => {
    const request = { target: { pluginID: 'p', route: { connection: 'c' } } };
    await client.Info({ pluginID: 'p', route: { connection: 'c' } });
    await client.History(request);
    await client.actionRuns(request);
    await client.Neighbourhood(request);
    await client.Find({ ...request, type: 't' });
    await client.Find({
      ...request,
      labels: { app: 'web' },
      name: 'web-1',
      key: { kind: 'net.ip', value: '10.0.0.1' },
    });
    await client.Linked({ ...request, types: ['t'] });
    await client.Dependents(request);
    const from = {
      pluginID: 'p',
      route: { connection: 'c' },
      reference: { address: { provider: 'p', authority: 'a', type: 't', scope: [], id: 'x' } },
    };
    await client.Path({ from, to: from, direction: 'any', hops: 2 });
    await client.Explain({ from, to: from });
    await client.Diff({ ...request, from: '1' });
    await client.Changes(request);
    await client.Coverage(request);
    await client.Statement({ ...request, text: 'MATCH (n) RETURN n' });
    await client.Catalog(request);
    expect(transport.call.mock.calls.map(([name]) => name)).toEqual(
      [
        'Info',
        'History',
        'ActionRuns',
        'Neighbourhood',
        'Find',
        'Find',
        'Linked',
        'Dependents',
        'Path',
        'Explain',
        'Diff',
        'Changes',
        'Coverage',
        'Statement',
        'Catalog',
      ].map((method) => `${service}.${method}`),
    );
  });
});
