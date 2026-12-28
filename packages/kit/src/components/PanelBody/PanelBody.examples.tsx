import { PanelBody, SectionCard, Text, type PanelRead } from '@omniviewdev/kit';

type Limit = { readonly name: string; readonly used: number; readonly limit: number };

// Fixed reads in place of the runtime's: one that has data, and two that were refused: one is not shared with the plugin, the other the person may not read.
const READY: PanelRead<readonly Limit[]> = {
  data: [{ name: 'CPU', used: 12, limit: 100 }],
  state: { phase: 'ready', freshness: 'live', coverage: 'complete', asOf: '2026-12-27T14:02:00Z' },
};
const NOT_SHARED: PanelRead<readonly Limit[] | undefined> = {
  data: undefined,
  state: {
    phase: 'denied',
    error: { message: 'This is not shared with this plugin.', reason: 'not_lent' },
  },
};
const NO_ACCESS: PanelRead<readonly Limit[] | undefined> = {
  data: undefined,
  state: { phase: 'denied', error: { message: 'Access to this data was refused.' } },
};

/** A panel of a fixed height over a read: the content once there is data, a dash and what there is none of, or the picture of why there is nothing. */
export const Limits = () => (
  <SectionCard title="Limits" meta="Acme Cost" mark={{ icon: 'box' }} rows={5}>
    <PanelBody read={READY} empty="No limits">
      {(limits) =>
        limits.map(({ name, used, limit }) => (
          <Text key={name}>{`${name} ${String(used)} of ${String(limit)}`}</Text>
        ))
      }
    </PanelBody>
  </SectionCard>
);

export const NotShared = () => (
  <SectionCard title="Limits" rows={5}>
    <PanelBody read={NOT_SHARED} empty="No limits">
      {() => null}
    </PanelBody>
  </SectionCard>
);

export const NoAccess = () => (
  <SectionCard title="Limits" rows={5}>
    <PanelBody read={NO_ACCESS} empty="No limits">
      {() => null}
    </PanelBody>
  </SectionCard>
);
