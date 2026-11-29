import { useEffect, useMemo } from 'react';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { DetailFocus } from './DetailFocus';
import { DetailFact } from './DetailScalar';
import { bindingLabel, overviewPoints, useDetailPoints, type DetailPoint } from './detailPlacements';
import type { DetailScope } from './detailScope';
import type { ExtensionBinding } from './extensionAuthority';

export function OverviewOutlets({ scope, content, strip }: {
  readonly scope: DetailScope; readonly content: NonNullable<OwnerDetailStrip['overview']>; readonly strip: OwnerDetailStrip;
}) {
  const { requests, duplicate } = useMemo(() => overviewPoints(scope, content), [scope, content]);
  const { displayed: points } = useDetailPoints(scope, requests);
  useEffect(() => {
    if (duplicate) {
      console.warn(`[extensions] Ignored repeated Overview outlet ${duplicate}.`);
    }
  }, [duplicate]);
  const cards: Array<{ point: DetailPoint; row: ExtensionBinding }> = [];
  for (const point of points) {
    for (const row of point.bindings) {
      if (cards.length === 4) {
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
