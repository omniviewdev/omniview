import { PLACEMENTS } from '@omniviewdev/runtime/internal/extensions-v1';
import { useEffect } from 'react';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { DetailFocus } from './DetailFocus';
import { DetailFact } from './DetailScalar';
import { bindingLabel, useDetailPoints, type DetailPoint, type OverviewPoints } from './detailPlacements';
import type { DetailScope } from './detailScope';
import type { ExtensionBinding } from './extensionAuthority';

export function OverviewOutlets({ scope, overview: { requests, duplicate }, strip }: {
  readonly scope: DetailScope; readonly overview: OverviewPoints; readonly strip: OwnerDetailStrip;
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

  const labels = cards.map(c => c.row);
  return <DetailFocus id={strip.id} selected={strip.selected}>
    {cards.map(({ point, row }) => <DetailFact key={`${point.placement.generation}/${row.generation}`} scope={scope} placement={point.placement} binding={row} label={bindingLabel(row, labels)} />)}
  </DetailFocus>;
}
