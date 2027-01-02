import { ErrorBody, LoadingRegion } from '@omniviewdev/kit';
import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { lazy, Suspense } from 'react';
import { PlacementBoundary, type GraphAsk } from '../../../page';
import type { RelationshipsSlotProps } from './port';
import { GRAPH_BROKEN, graphOf } from './section';

// What a detail page is given to draw a tab of kind `graph` with (`DetailPage`'s `graph`). The drawing is one for one object and one walk: another object, another record of the same name and another walk are each another drawing, read anew.

const ObjectGraph = lazy(async () => import('./ObjectGraph'));

type ObjectGraphSlotProps = RelationshipsSlotProps & { readonly asked: GraphAsk };

export function ObjectGraphSlot({ request, show, asked, ...rest }: ObjectGraphSlotProps) {
  const { plugin, connection, reference } = request;
  const address = addressKey(reference.address);
  const identity = JSON.stringify([
    plugin,
    connection,
    address ?? '',
    reference.incarnation ?? '',
    asked.walk,
  ]);
  return (
    <PlacementBoundary
      placement="host/object-graph"
      resetKey={identity}
      fallback={(retry) => <ErrorBody title={GRAPH_BROKEN} onRetry={retry} />}
    >
      <Suspense fallback={<LoadingRegion label={graphOf(asked.name)} />}>
        <ObjectGraph
          key={identity}
          {...rest}
          request={{ ...request, walk: asked.walk }}
          show={address ? show : undefined}
          asked={asked}
        />
      </Suspense>
    </PlacementBoundary>
  );
}
