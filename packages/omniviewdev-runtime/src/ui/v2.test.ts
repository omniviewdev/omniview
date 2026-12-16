import { describe, expect, expectTypeOf, it } from 'vitest';
import * as main from '../index';
import * as curated from './v2';

// `@omniviewdev/runtime/ui/v2` is the one module of this package a new-UI plugin imports. These are its run-time names, written out: a name added here
// is a reviewed change to the contract (and to `api/ui-v2.api.md`), not a side effect of a re-export. The types are checked by the API report.
const VALUES = [
  'ErrorTypes',
  'addressKey',
  'axisChangesOf',
  'callAction',
  'connectionVisualKey',
  'coverageUnitsOf',
  'createHistoryDouble',
  'defaultVersionRow',
  'detailStateOf',
  'extensionRootOf',
  'folderVisualKey',
  'gapSpansOf',
  'ghostOf',
  'hueOf',
  'idOfEdge',
  'instantOfVersionRow',
  'isCancelledError',
  'joinTail',
  'joinVersions',
  'jsonToValue',
  'listConnections',
  'listSourceStateOf',
  'membersOf',
  'notedGroups',
  'openLogSession',
  'openResource',
  'parseAppError',
  'pluginData',
  'populationOf',
  'recordedOfVersion',
  'resolveResourceSchema',
  'resourceVisualKey',
  'sameNeighbourhood',
  'sceneOf',
  'scopeKeyOf',
  'settledMillis',
  'sortedScope',
  'typeVisualKey',
  'unobservedSet',
  'useBinding',
  'useConnectionMetadata',
  'useConnectionReadiness',
  'useConnections',
  'useMetricCatalog',
  'useMetricObservation',
  'useResolvedResourceTarget',
  'useResourceTypes',
  'useResources',
  'useTableMetricObservation',
  'useVisual',
  'useWatchedVisual',
  'valueToJSON',
  'versionAt',
  'versionDetailOf',
  'versionRowsOf',
  'versionsCompare',
  'visualOf',
  'visualSource',
  'withGhost',
] as const;

// These names belong only to this entry. Its useConnectionMetadata wraps the main entry's positional function.
const ONLY_HERE: readonly string[] = [
  'addressKey', 'axisChangesOf', 'defaultVersionRow', 'gapSpansOf', 'ghostOf', 'hueOf', 'idOfEdge', 'instantOfVersionRow', 'joinTail', 'joinVersions', 'membersOf', 'notedGroups', 'recordedOfVersion', 'sameNeighbourhood', 'sceneOf', 'settledMillis', 'versionAt', 'versionDetailOf', 'versionRowsOf',
  'versionsCompare', 'visualOf', 'withGhost',
  'callAction', 'connectionVisualKey', 'coverageUnitsOf', 'createHistoryDouble', 'detailStateOf', 'extensionRootOf', 'folderVisualKey', 'listConnections', 'listSourceStateOf', 'openLogSession', 'openResource', 'pluginData', 'populationOf', 'resolveResourceSchema',
  'resourceVisualKey', 'scopeKeyOf', 'sortedScope', 'typeVisualKey', 'unobservedSet', 'useBinding', 'useConnectionMetadata', 'useVisual', 'useWatchedVisual', 'visualSource',
];

describe('@omniviewdev/runtime/ui/v2', () => {
  it('exposes exactly the curated owner values', () => {
    expect(Object.keys(curated).sort()).toEqual([...VALUES]);
    expect('resolveResourceSchema' in main).toBe(false);
    expect('extensionRootOf' in main).toBe(false);
    expectTypeOf({}).not.toMatchTypeOf<curated.ExtensionRootV1>();
    expectTypeOf(curated.extensionRootOf).returns.toEqualTypeOf<curated.ExtensionRootV1 | undefined>();
  });

  it('serves the main entry\'s own functions, not copies: the host mounts the providers they read once', () => {
    for (const name of VALUES.filter((each) => !ONLY_HERE.includes(each))) {
      expect(curated[name], name).toBe(main[name as keyof typeof main]);
    }
  });

  it('keeps the previous UI library, the router and the activity surfaces out of it', () => {
    const names = new Set(Object.keys(curated));
    for (const name of ['ActivityProvider', 'ConnectionBoundary', 'usePluginRouter', 'Link', 'useResourceMutations', 'useResourceSearch',
      'extensionRootProof', 'subscribeExtensionRoot', 'CollectionRootSource']) {
      expect(names.has(name), name).toBe(false);
    }
  });
});
