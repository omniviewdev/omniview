import { PLACEMENTS } from '@omniviewdev/runtime/internal/extensions-v2';
import { useCallback, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { DetailFocus } from './DetailFocus';
import { DetailFact } from './DetailScalar';
import { pluginOf } from './extensionDeclarations';
import { Still } from './Still';
import { bindingLabel, useDetailPoints, type DetailPoint, type OverviewPoints } from './detailPlacements';
import type { DetailScope } from './detailScope';
import type { ExtensionBinding } from './extensionAuthority';

type Props = {
  readonly scope: DetailScope | undefined; readonly overview: OverviewPoints | undefined; readonly strip: OwnerDetailStrip;
  /** What stands after the owner's cards: the host's, which come with these and not before them, so that these push none. */
  readonly children: ReactNode;
};

/** The cards of the owner's outlets. They are loaded with the first page whose view has outlets. */
export default function OverviewOutlets({ scope, overview, strip, children }: Props) {
  return <>
    {scope && overview && <Cards key={scope.extensionScopeKey} scope={scope} overview={overview} strip={strip} />}
    {children}
  </>;
}

function Cards({ scope, overview: { requests, duplicate }, strip }: { readonly scope: DetailScope; readonly overview: OverviewPoints; readonly strip: OwnerDetailStrip }) {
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

  // The card of a plugin that is updated or started again keeps its place while there is none to draw.
  const [offers, setOffers] = useState<readonly string[]>([]);
  const { authority } = scope;
  const subscribe = useCallback((notify: () => void) => authority.subscribeCatalogue(notify), [authority]);
  const staying = useSyncExternalStore(subscribe, () => offers.filter(offer => authority.standing(pluginOf(offer)) === 'starting').join('\n'));
  const places = cards.map(card => card.row.offer);
  for (const [at, offer] of offers.entries()) {
    if (!places.includes(offer) && staying.split('\n').includes(offer)) {
      places.splice(at, 0, offer);
    }
  }

  if (places.join('\n') !== offers.join('\n')) {
    setOffers(places);
  }

  const labels = cards.map(c => c.row);
  return <DetailFocus id={strip.id} selected={strip.selected}>
    {places.map((offer) => {
      const card = cards.find(one => one.row.offer === offer);
      return <Still key={offer} authority={authority} plugin={pluginOf(offer)}>
        {card && <DetailFact key={`${card.point.placement.generation}/${card.row.generation}`} scope={scope} placement={card.point.placement} binding={card.row} label={bindingLabel(card.row, labels)} refreshes={strip.refreshes} />}
      </Still>;
    })}
  </DetailFocus>;
}
