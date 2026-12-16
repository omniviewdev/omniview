import { relationshipsPortOf, type RelationshipsSource } from './port';
import type { RelationshipsRequest } from './read';
import type { Refreshes } from './refreshes';
import { RelationshipsSection, type PageOf } from './RelationshipsSection';

// The section over the window's sources, in the chunk that is read after the page's first paint with the section itself: the port that reads and follows for it is made here, so that the entry of the window holds only what stands in the section's place.

type Props = {
  readonly source: RelationshipsSource;
  readonly request: RelationshipsRequest;
  readonly refreshes: Refreshes;
  readonly pageOf?: PageOf | undefined;
};

export function ConnectedSection({ source, request, refreshes, pageOf }: Props) {
  return <RelationshipsSection port={relationshipsPortOf(source)} request={request} refreshes={refreshes} pageOf={pageOf} />;
}
