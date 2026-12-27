import { PLACEMENTS } from '@omniviewdev/runtime/internal/extensions-v2';
import { useEffect, type ReactNode } from 'react';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { DetailFocus } from './DetailFocus';
import { DetailFact } from './DetailScalar';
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
    {scope && overview && <Cards scope={scope} overview={overview} strip={strip} />}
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

  const labels = cards.map(c => c.row);
  return <DetailFocus id={strip.id} selected={strip.selected}>
    {cards.map(({ point, row }) => <DetailFact key={`${point.placement.generation}/${row.generation}`} scope={scope} placement={point.placement} binding={row} label={bindingLabel(row, labels)} refreshes={strip.refreshes} />)}
  </DetailFocus>;
}
