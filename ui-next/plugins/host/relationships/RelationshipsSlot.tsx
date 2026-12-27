import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { lazy, useContext } from 'react';
import { HostSection } from '../HostSection';
import { RELATIONSHIPS_LAYOUTS } from '../layout/pageLayouts';
import { ColumnLayoutsContext } from '../../../page/columnLayout';
import type { RelationshipsSlotProps } from './port';
import { SECTION_ID, TITLE } from './section';

// What a detail page is given to draw its Relationships section with (`DetailPage`'s `relationships`). The section is for one object: another object, another record of the same name (its incarnation), is another section.

const ConnectedSection = lazy(async () => import('./ConnectedSection'));

export function RelationshipsSlot({ source, request, refreshes, show }: RelationshipsSlotProps) {
  'use no memo';

  const { plugin, connection, reference } = request;
  // The layout as the page is made: the place keeps the height of that one.
  const layout = useContext(ColumnLayoutsContext)?.pages.snapshot(RELATIONSHIPS_LAYOUTS.page).layout === 'graph' ? 'graph' : 'list';
  // The same key names this section and the resource in the Graph route. Without it, opening Graph would land on the finder instead.
  const address = addressKey(reference.address);
  return (
    <HostSection id={SECTION_ID} title={TITLE} identity={JSON.stringify([plugin, connection, address ?? '', reference.incarnation ?? ''])}
      keeps={{ kind: `${SECTION_ID} ${plugin} ${reference.address.type}`, layout }}>
      <ConnectedSection source={source} request={request} refreshes={refreshes} show={address ? show : undefined} />
    </HostSection>
  );
}
