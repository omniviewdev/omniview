import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { lazy } from 'react';
import { HostSection } from '../detail/HostSection';
import type { RelationshipsSlotProps } from './port';
import { SECTION_ID, TITLE } from './section';

// What a detail page is given to draw its Relationships section with (`DetailPage`'s `relationships`). The section is for one object: another object, another record of the same name (its incarnation), is another section.

const ConnectedSection = lazy(async () => import('./ConnectedSection'));

export function RelationshipsSlot({
  source,
  request,
  refreshes,
  present,
  show,
}: RelationshipsSlotProps) {
  'use no memo';

  const { plugin, connection, reference } = request;
  // The same key names this section and the resource in the Graph route. Without it, opening Graph would land on the finder instead.
  const address = addressKey(reference.address);
  return (
    <HostSection
      id={SECTION_ID}
      title={TITLE}
      identity={JSON.stringify([plugin, connection, address ?? '', reference.incarnation ?? ''])}
    >
      <ConnectedSection
        source={source}
        request={request}
        refreshes={refreshes}
        present={present}
        show={address ? show : undefined}
      />
    </HostSection>
  );
}
