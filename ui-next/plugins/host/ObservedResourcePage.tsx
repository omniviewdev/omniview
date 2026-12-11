import { KeyValue, PageHeader, Stack, Text } from '@omniviewdev/kit';
import { resourceVisualKey, typeVisualKey } from '@omniviewdev/runtime/ui/v1';
import { useLayoutEffect } from 'react';
import { useDrawnPage } from '../../shell';
import { useTabsSelector } from '../../shell/tabs/hooks';
import { isPlainObject } from '../../shell/core/tabs/json';
import type { HostPageDefinition, HostPageProps } from './hostPages';
import { usePageMemory } from './pageMemory';
import { OBSERVED_RESOURCE_PAGE, OBSERVED_UNAVAILABLE, observedPluginName, type ObservedIdentity } from './resourceSearch';

const TITLE = 'Observed resource';

function isIdentity(value: unknown): value is ObservedIdentity {
  return isPlainObject(value) && typeof value.identifierOnly === 'boolean' &&
    typeof value.name === 'string' && typeof value.namespace === 'string' && typeof value.kind === 'string' &&
    typeof value.plugin === 'string' && typeof value.connection === 'string' && typeof value.id === 'string' &&
    typeof value.addressKey === 'string' && typeof value.provider === 'string' && typeof value.type === 'string';
}

function Identity({ identity, plugins, connections }: {
  readonly identity: ObservedIdentity;
  readonly plugins: HostPageProps['plugins'];
  readonly connections: HostPageProps['connections'];
}) {
  const plugin = observedPluginName(plugins, identity.plugin);
  const connection = connections?.store.getSnapshot().connections.find((entry) => entry.plugin === identity.plugin && entry.key === identity.connection)?.name;
  return (
    <>
      <PageHeader title={identity.name} note={identity.identifierOnly ? 'Resource identifier' : undefined} tile={{ icon: 'box', visual: resourceVisualKey(identity.addressKey), type: typeVisualKey(identity.provider, identity.type) }} />
      <Stack gap={12} pad={16}>
        <Text as="p" tone="muted">Read-only identity. Verified when opened.</Text>
        <KeyValue rows={[
          { label: 'Kind', value: identity.kind },
          { label: 'Plugin', value: plugin },
          ...(connection === undefined ? [] : [{ label: 'Connection', value: connection }]),
          ...(identity.namespace === '' ? [] : [{ label: 'Namespace', value: identity.namespace }]),
          { label: 'ID', value: identity.id, mono: true },
        ]} />
      </Stack>
    </>
  );
}

function ObservedResourcePage({ tabs, tabId, plugins, connections }: HostPageProps) {
  const drawn = useDrawnPage();
  const memory = usePageMemory(tabs, tabId);
  // null means hidden; undefined means this visit has already consumed its reveal.
  const reveal = useTabsSelector(tabs, (state) => state.active !== tabId || drawn?.current() === false ? null : tabs.selectors.reveal(state, tabId));
  const offered = reveal?.source === 'search' && reveal.route.contribution === OBSERVED_RESOURCE_PAGE ? reveal.payload : undefined;
  const fresh = isIdentity(offered) ? offered : undefined;
  const seq = reveal?.seq;
  useLayoutEffect(() => {
    if (seq !== undefined && fresh !== undefined && drawn?.current() !== false) {
      // Page memory belongs to this visit, not to saved sessions or transferred tabs.
      memory.write(fresh);
      tabs.consumeReveal(tabId, seq);
    }
  }, [drawn, fresh, memory, seq, tabs, tabId]);

  if (reveal === null) {
    return null;
  }

  const remembered = fresh === undefined ? memory.read() : undefined;
  const identity = fresh ?? (isIdentity(remembered) ? remembered : undefined);
  return identity === undefined
    ? <><PageHeader title={TITLE} /><Stack pad={16}><Text as="p">{OBSERVED_UNAVAILABLE}</Text></Stack></>
    : <Identity identity={identity} plugins={plugins} connections={connections} />;
}

export const observedResourcePage: HostPageDefinition = {
  id: OBSERVED_RESOURCE_PAGE, title: TITLE, icon: 'box', singleton: false, layout: 'document', transient: true, Page: ObservedResourcePage,
};
