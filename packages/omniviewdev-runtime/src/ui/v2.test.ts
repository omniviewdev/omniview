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
  'defaultVersionRow',
  'describedVisualKey',
  'detailStateOf', 'exactAt', 'exactBody',
  'extensionRootOf',
  'folderVisualKey',
  'gapSpansOf',
  'ghostOf',
  'graphAttributes',
  'graphHintAttributes',
  'graphLensChoices',
  'graphLenses',
  'hueOf',
  'idOfEdge',
  'instantOfVersionRow',
  'isCancelledError',
  'joinTail',
  'joinVersions',
  'jsonToValue',
  'linkedRead',
  'listConnections',
  'listSourceStateOf',
  'membersOf',
  'notedGroups',
  'offeredGraphLenses',
  'openLogSession',
  'openResource',
  'openSignalLogs',
  'parseAppError',
  'pluginData',
  'populationOf',
  'projectGraph',
  'readField',
  'recordedOfVersion',
  'resourceVisualKey',
  'roleOf',
  'runAction',
  'sameNeighbourhood',
  'sceneOf',
  'scopeKeyOf',
  'settledMillis',
  'sortedScope',
  'telemetry',
  'typeVisualKey',
  'unobservedSet',
  'useBinding',
  'useConnectionFindings',
  'useConnectionMetadata',
  'useConnectionReadiness',
  'useConnections',
  'useDraft',
  'useFindings',
  'useGraphSignalDemand',
  'useMetricCatalog',
  'useMetricObservation',
  'useObject',
  'useObjects',
  'useOpenPage',
  'usePageObject',
  'useResolvedResourceTarget',
  'useResourceTypes',
  'useSignalCatalog',
  'useSignalEvents',
  'useSignalQuery',
  'useTableMetricObservation',
  'useTableSignalDemand',
  'useUnsaved',
  'useViewParams',
  'useViewTitle',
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
  'addressKey', 'axisChangesOf', 'defaultVersionRow', 'gapSpansOf', 'ghostOf', 'graphAttributes', 'graphHintAttributes', 'graphLensChoices', 'graphLenses', 'hueOf', 'idOfEdge', 'instantOfVersionRow', 'joinTail', 'joinVersions',
  'membersOf', 'notedGroups', 'offeredGraphLenses', 'projectGraph', 'recordedOfVersion', 'roleOf', 'sameNeighbourhood', 'sceneOf', 'settledMillis', 'useGraphSignalDemand', 'versionAt', 'versionDetailOf', 'versionRowsOf', 'versionsCompare', 'visualOf', 'withGhost',
  'useConnectionFindings', 'useDraft', 'useFindings', 'callAction', 'connectionVisualKey', 'coverageUnitsOf', 'describedVisualKey', 'detailStateOf', 'extensionRootOf', 'folderVisualKey', 'linkedRead', 'listConnections', 'listSourceStateOf', 'openLogSession', 'openResource', 'openSignalLogs', 'pluginData', 'populationOf', 'readField',
  'resourceVisualKey',
  'runAction',
  'scopeKeyOf', 'sortedScope', 'telemetry', 'typeVisualKey', 'unobservedSet', 'useBinding', 'useConnectionMetadata', 'useObject', 'useObjects', 'usePageObject', 'useSignalCatalog', 'useSignalEvents', 'useSignalQuery', 'useTableSignalDemand', 'useOpenPage', 'useUnsaved', 'useViewParams', 'useViewTitle', 'useVisual', 'useWatchedVisual', 'visualSource',
];

describe('@omniviewdev/runtime/ui/v2', () => {
  it('exposes exactly the curated owner values', () => {
    expect(Object.keys(curated).sort()).toEqual([...VALUES]);
    expect('extensionRootOf' in main).toBe(false);
    expect('projectGraph' in main).toBe(false);
    expectTypeOf({}).not.toMatchTypeOf<curated.ExtensionRootV1>();
    expectTypeOf(curated.extensionRootOf).returns.toEqualTypeOf<curated.ExtensionRootV1 | undefined>();
  });

  it('leaves `useResources` to the main entry, which the old app reads: a plugin reads through `useBinding`', () => {
    expect('useResources' in curated).toBe(false);
    expect('UseResourcesOptions' in curated).toBe(false);
    expect(typeof main.useResources).toBe('function');
  });

  it('serves the main entry\'s own functions, not copies: the host mounts the providers they read once', () => {
    for (const name of VALUES.filter((each) => !ONLY_HERE.includes(each))) {
      expect(curated[name], name).toBe(main[name as keyof typeof main]);
    }
  });

  it('serves a plugin neither the host\'s telemetry client nor its diagnostics client, nor a way to reach the host recorder', () => {
    const names = new Set(Object.keys(curated));
    for (const name of ['TelemetryClient', 'DiagnosticsClient', 'setFrontendSpanRecorder', 'sealFrontendSpanRecorder', 'recordFrontendSpan', 'reportFrontendRecorderAttempt']) {
      expect(names.has(name), name).toBe(false);
    }
  });

  it('answers a frozen handle that records nothing when no page owns the entry', () => {
    const handle = curated.telemetry();
    expect(Object.isFrozen(handle)).toBe(true);
    expect(curated.telemetry()).toBe(handle);
    const span = handle.startSpan('anything', { 'plugin.x': 1 });
    expect(() => {
      span.end(true);
      handle.recordSpan('anything', {}, 0, 1, false);
      handle.count('anything');
      handle.observe('anything', 3);
      handle.event('anything');
    }).not.toThrow();
  });

  it('keeps the previous UI library, the router and the activity surfaces out of it', () => {
    const names = new Set(Object.keys(curated));
    for (const name of ['ActivityProvider', 'ConnectionBoundary', 'usePluginRouter', 'Link', 'useResourceMutations', 'useResourceSearch',
      'extensionRootProof', 'subscribeExtensionRoot', 'CollectionRootSource']) {
      expect(names.has(name), name).toBe(false);
    }
  });
});
