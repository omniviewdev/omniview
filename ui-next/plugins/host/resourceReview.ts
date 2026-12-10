import { extensionRootProof, subscribeExtensionRoot } from '@omniviewdev/runtime/internal/extensions-v1';
import { extensionRootOf, type HostRecord, type ResourceAddress } from '@omniviewdev/runtime/ui/v1';
import { captureConnectionReadiness, connectionReadinessStore } from '../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import type { Location } from '../../shell/core/tabs';
import type { InlineDetailSource } from '../../shell/inlineDetailLayout';
import type { ReviewRoute } from '../contract/admit';
import type { PluginSource } from './contributions';
import { detailResourceParams, type PlaceHost } from './detailScope';
import { sameLoad } from './pluginStore';

/** Match the admitted type, identity and every qualifier, including if one side has no scope. */
export function reviewAddressMatches(address: ResourceAddress, locator: ReviewRoute, routeParams: Readonly<Record<string, unknown>>): boolean {
  const { identity } = locator;
  const params = detailResourceParams(identity, routeParams);
  const typeParam = typeof locator.type === 'string' ? undefined : locator.type.param;
  if (params?.[identity.name] !== address.id ||
    (typeParam === undefined ? locator.type : params[typeParam]) !== address.type) {
    return false;
  }

  const dimensions = Object.keys(params).filter(key => key !== identity.name && key !== typeParam);
  return address.scope.length === dimensions.length && dimensions.every(dimension =>
    address.scope.some(entry => entry.dimension === dimension && entry.value === params[dimension]));
}

/** The slot receives only an issued live root, never the manifest, draft, revision or permissions. Native re-admits that root before it loads any bytes. */
export function inlineEditorSource(
  plugins: PluginSource, host: PlaceHost, location: Location, locator: ReviewRoute | undefined, connection: string | undefined,
  record: HostRecord | undefined, refresh: () => Promise<void>,
): InlineDetailSource | undefined {
  const { entry, route, tabs, tabId, connections } = host;
  if (!record || !locator || !connection || !connections) return undefined;
  const root = extensionRootOf(record);
  const proof = root === undefined ? undefined : extensionRootProof(root);
  if (!root || !proof || proof.owner !== entry.id || proof.connection !== connection ||
    !reviewAddressMatches(proof.reference.address, locator, route.params) || record.record.coverage.kind !== 'complete' ||
    record.record.coverage.paths.length !== 0 || !record.record.sourceRevision) return undefined;
  const readiness = captureConnectionReadiness(entry.id, connection);
  if (readiness === undefined) return undefined;
  const available = () => {
    if (tabs.getSnapshot().tabs[tabId]?.location !== location || !readiness.current() ||
      !sameLoad(plugins.getSnapshot().find(candidate => candidate.id === entry.id), entry)) return false;
    const row = connections.getSnapshot().connections.find(candidate => candidate.plugin === entry.id && candidate.key === connection);
    return row !== undefined && row.busy === undefined;
  };
  return {
    root: proof, tab: tabId, location, refresh,
    available, current: () => available() && extensionRootProof(root) === proof,
    watch: changed => {
      const release = [plugins.subscribe(changed), subscribeExtensionRoot(root, changed), connections.subscribe(changed),
        connectionReadinessStore(entry.id, connection).subscribe(changed)];
      return () => { for (const off of release) off(); };
    },
  };
}
