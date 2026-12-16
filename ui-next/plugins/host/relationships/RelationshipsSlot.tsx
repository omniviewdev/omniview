import { ErrorBody, SectionCard } from '@omniviewdev/kit';
import { resourceKeyOf } from '@omniviewdev/runtime/ui/v2';
import { lazy, Suspense } from 'react';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
import type { RelationshipsSource } from './port';
import type { RelationshipsRequest } from './read';
import type { Refreshes } from './refreshes';
import type { PageOf } from './RelationshipsSection';
import { FAILED_TO_DISPLAY, SECTION_ID, TITLE } from './section';

// What a detail page is given to draw its Relationships section with (`DetailPage`'s `relationships`): the section in a boundary of its own, so that what it does while it draws is its failure and no other part of the page's, and read after the page's first
// paint, so that the entry of the window does not carry it. The section is for one object: another object, another record of the same name (its incarnation), is another section and reads once when it is drawn.

const ConnectedSection = lazy(async () => import('./ConnectedSection').then(({ ConnectedSection: Section }) => ({ default: Section })));

type Props = {
  /** The window's reads, follower, authority and catalog: the section makes its port of them when its code has come. */
  readonly source: RelationshipsSource;
  readonly request: RelationshipsRequest;
  /** The page's Refresh: the section reads again when it is asked. */
  readonly refreshes: Refreshes;
  /** Where a row opens: the page that shows a resource it lists, as a link, or nothing when there is none. Absent: no row opens. */
  readonly pageOf?: PageOf | undefined;
};

/** What names the object a section is for: the same text for the same object, whatever order its address was written in. */
const identityOf = ({ plugin, connection, reference }: RelationshipsRequest): string => JSON.stringify([plugin, connection, resourceKeyOf(reference.address), reference.incarnation ?? '']);

export function RelationshipsSlot({ source, request, refreshes, pageOf }: Props) {
  const identity = identityOf(request);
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
      <Suspense fallback={null}>
        <ConnectedSection key={identity} source={source} request={request} refreshes={refreshes} pageOf={pageOf} />
      </Suspense>
    </PlacementBoundary>
  );
}
