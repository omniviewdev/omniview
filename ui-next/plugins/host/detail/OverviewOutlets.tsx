import { PLACEMENTS } from '@omniviewdev/runtime/internal/extensions-v2';
import { useCallback, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react';
import type { OwnerDetailStrip } from '../../../page/DetailPage';
import { DetailFocus } from './DetailFocus';
import { DetailFact } from './DetailScalar';
import { pluginOf } from '../extensions/extensionDeclarations';
import { Still } from '../extensions/Still';
import {
  bindingLabel,
  useDetailPoints,
  type DetailPoint,
  type OverviewPoints,
} from './detailPlacements';
import type { DetailScope } from './detailScope';
import type { ExtensionBinding } from '../extensions/extensionAuthority';

type Props = {
  readonly scope: DetailScope | undefined;
  readonly overview: OverviewPoints | undefined;
  readonly strip: OwnerDetailStrip;
  /** What stands after the owner's cards: the host's, which come with these and not before them, so that these push none. */
  readonly children: ReactNode;
};

/** The cards of the owner's outlets. They are loaded with the first page whose view has outlets. */
export default function OverviewOutlets({ scope, overview, strip, children }: Props) {
  return (
    <>
      {scope && overview && (
        <Cards key={scope.extensionScopeKey} scope={scope} overview={overview} strip={strip} />
      )}
      {children}
    </>
  );
}

function Cards({
  scope,
  overview: { requests, duplicate },
  strip,
}: {
  readonly scope: DetailScope;
  readonly overview: OverviewPoints;
  readonly strip: OwnerDetailStrip;
}) {
  const { displayed: points } = useDetailPoints(scope, requests);
  useEffect(() => {
    if (duplicate) {
      console.warn(`[extensions] Ignored repeated Overview outlet ${duplicate}.`);
    }
  }, [duplicate]);
  const cards: Array<{ point: DetailPoint; row: ExtensionBinding }> = [];
  for (const point of points) {
    for (const row of point.bindings) {
      if (cards.length === PLACEMENTS['overview-section'].caps.surface) {
        break;
      }

      cards.push({ point, row });
    }
  }

  // The card of a plugin that is updated or started again keeps its place while there is none to draw. A place is of an outlet and an offer: one offer may be at several.
  const [stood, setStood] = useState<
    ReadonlyArray<{ readonly key: string; readonly offer: string }>
  >([]);
  const { authority } = scope;
  const subscribe = useCallback(
    (notify: () => void) => authority.subscribeCatalogue(notify),
    [authority],
  );
  const staying = useSyncExternalStore(subscribe, () =>
    stood
      .filter((place) => authority.standing(pluginOf(place.offer)) === 'starting')
      .map((place) => place.key)
      .join('\n'),
  );
  const drawn = new Map(
    cards.map((card) => [`${card.point.placement.point} ${card.row.offer}`, card]),
  );
  const places = [...drawn].map(([key, card]) => ({ key, offer: card.row.offer }));
  const kept = staying.split('\n');
  for (const [at, place] of stood.entries()) {
    if (!drawn.has(place.key) && kept.includes(place.key)) {
      places.splice(at, 0, place);
    }
  }

  if (places.length !== stood.length || places.some((place, at) => place.key !== stood[at].key)) {
    setStood(places);
  }

  const labels = cards.map((c) => c.row);
  return (
    <DetailFocus id={strip.id} selected={strip.selected}>
      {places.map(({ key, offer }) => {
        const card = drawn.get(key);
        return (
          <Still key={key} authority={authority} plugin={pluginOf(offer)}>
            {card && (
              <DetailFact
                key={`${card.point.placement.generation}/${card.row.generation}`}
                scope={scope}
                placement={card.point.placement}
                binding={card.row}
                label={bindingLabel(card.row, labels)}
                refreshes={strip.refreshes}
              />
            )}
          </Still>
        );
      })}
    </DetailFocus>
  );
}
