import { ErrorBody, SectionCard } from '@omniviewdev/kit';
import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { lazy, Suspense, useEffect, useState } from 'react';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
import { afterFrames } from '../afterFrames';
import type { RelationshipsSlotProps } from './port';
import { FAILED_TO_DISPLAY, SECTION_ID, TITLE } from './section';

// What a detail page is given to draw its Relationships section with (`DetailPage`'s `relationships`): the section in a boundary of its own, so that what it does while it draws is its failure and no other part of the page's, and read after the page's first
// paint, so that the entry of the window does not carry it. The section is for one object: another object, another record of the same name (its incarnation), is another section and reads once when it is drawn.

const ConnectedSection = lazy(async () => import('./ConnectedSection').then(({ ConnectedSection: Section }) => ({ default: Section })));

// A resolved lazy import mounts synchronously on subsequent visits. Keep the
// graph's binding and catalog reads out of the detail's first commit too.
function AfterDetailPaint(props: RelationshipsSlotProps) {
  const [ready, setReady] = useState(false);
  useEffect(() => afterFrames(() => {
    setReady(true);
  }), []);
  return ready ? <Suspense fallback={null}><ConnectedSection {...props} /></Suspense> : null;
}

export function RelationshipsSlot({ source, request, refreshes, history }: RelationshipsSlotProps) {
  const { plugin, connection, reference } = request;
  // The same key names this section and the resource in the Graph route. Without it, opening Graph would land on the finder instead.
  const address = addressKey(reference.address);
  const identity = JSON.stringify([plugin, connection, address ?? '', reference.incarnation ?? '']);
  return (
    <PlacementBoundary
      placement={SECTION_ID}
      resetKey={identity}
      fallback={(retry) => (
        <SectionCard title={TITLE} data-detail-section={SECTION_ID}>
          <ErrorBody title={FAILED_TO_DISPLAY} onRetry={retry} />
        </SectionCard>
      )}
    >
      <AfterDetailPaint key={identity} source={source} request={request} refreshes={refreshes} history={address ? history : undefined} />
    </PlacementBoundary>
  );
}
