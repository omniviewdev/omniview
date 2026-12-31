import { relationshipsPortOf, type RelationshipsSlotProps } from './port';
import { RelationshipsSection } from './RelationshipsSection';

// The section over the window's sources, in the chunk that is read after the page's first paint with the section itself: the port that reads and follows for it is made here, so that the entry of the window holds only what stands in the section's place.

export default function ConnectedSection({
  source,
  request,
  refreshes,
  present,
  show,
}: RelationshipsSlotProps) {
  // The canvas cannot substitute a selected neighbour, which may belong to a different connection.
  const openInGraph = show === undefined ? undefined : () => show(request.reference);
  return (
    <RelationshipsSection
      port={relationshipsPortOf(source)}
      request={request}
      refreshes={refreshes}
      present={present}
      openInGraph={openInGraph}
    />
  );
}
