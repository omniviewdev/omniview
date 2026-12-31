import { describe, expect, expectTypeOf, it } from 'vitest';
import * as curated from './v2';

// `@omniviewdev/runtime/ui/v2` is the one module of this package a new-UI plugin imports. These are its run-time names, written out: a name added here
// is a reviewed change to the contract (and to `api/ui-v2.api.md`), not a side effect of a re-export. The types are checked by the API report.
const VALUES = [
  'ErrorTypes',
  'RunLine',
  'actionRunResultOf',
  'addressKey',
  'axisChangesOf',
  'callAction',
  'connectionIdentity',
  'connectionVisualKey',
  'coverageUnitsOf',
  'createObject',
  'defaultVersionRow',
  'describedVisualKey',
  'detailStateOf',
  'exactAt',
  'exactBody',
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
  'newPress',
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
  'useActionRun',
  'useBinding',
  'useConnectionFindings',
  'useConnectionMetadata',
  'useConnectionReadiness',
  'useConnections',
  'useDraft',
  'useFindings',
  'useObject',
  'useObjects',
  'useOpenPage',
  'usePageObject',
  'useResolvedResourceTarget',
  'useResourceTypes',
  'useRun',
  'useRuns',
  'useSignalCatalog',
  'useSignalEvents',
  'useSignalQuery',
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

describe('@omniviewdev/runtime/ui/v2', () => {
  it('exposes exactly the curated owner values', () => {
    expect(Object.keys(curated).sort()).toEqual([...VALUES]);
    expectTypeOf({}).not.toMatchTypeOf<curated.ExtensionRootV1>();
    expectTypeOf(curated.extensionRootOf).returns.toEqualTypeOf<
      curated.ExtensionRootV1 | undefined
    >();
  });

  it("serves a plugin neither the host's telemetry client nor its diagnostics client, nor a way to reach the host recorder", () => {
    const names = new Set(Object.keys(curated));
    for (const name of [
      'TelemetryClient',
      'DiagnosticsClient',
      'setFrontendSpanRecorder',
      'sealFrontendSpanRecorder',
      'recordFrontendSpan',
      'reportFrontendRecorderAttempt',
    ]) {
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

  it("keeps the activity provider and the store's own proofs out of it", () => {
    const names = new Set(Object.keys(curated));
    for (const name of [
      'ActivityProvider',
      'extensionRootProof',
      'subscribeExtensionRoot',
      'CollectionRootSource',
    ]) {
      expect(names.has(name), name).toBe(false);
    }
  });
});
