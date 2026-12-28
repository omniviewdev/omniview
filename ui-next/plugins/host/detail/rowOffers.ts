import type { ListPageDefinition } from '@omniviewdev/runtime/ui/pages/v1';
import { useContext, useLayoutEffect, useState } from 'react';
import { outletOf, type NamedOutlet } from './detailPlacements';
import type { ExtensionBinding } from '../extensions/extensionAuthority';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import type { PluginEntry } from '../../loader/pluginStore';

/** The point the owner gives a list's rows, as it says of one of them; none where its adapter fails or gives none. */
export function rowOutletOf<TRow>(
  owner: string,
  { rowOutlet }: Pick<ListPageDefinition<TRow>, 'rowOutlet'>,
  row: TRow | undefined,
): NamedOutlet | undefined {
  try {
    return rowOutlet === undefined || row === undefined
      ? undefined
      : outletOf(owner, rowOutlet(row));
  } catch {
    return undefined;
  }
}

const NO_OFFERS: readonly ExtensionBinding[] = [];

/** What other plugins offer at the menu points of the list's owner, and at the host's own of a resource where the list's rows have one. */
export function useRowOffers({ id, generation }: PluginEntry, ofResources: boolean) {
  const authority = useContext(ExtensionAuthorityContext);
  const [offers, setOffers] = useState({ own: NO_OFFERS, host: NO_OFFERS });
  useLayoutEffect(() => {
    if (!authority || generation === undefined) {
      return undefined;
    }

    const read = () => {
      const own = authority.menuBindings(id, generation);
      const host = ofResources ? authority.point('host/resource-item') : NO_OFFERS;
      setOffers((held) => (same(held.own, own) && same(held.host, host) ? held : { own, host }));
    };

    const stops = [
      authority.subscribeMenuBindings(id, generation, read),
      ofResources ? authority.subscribePoint('host/resource-item', read) : undefined,
    ];
    read();
    return () => {
      for (const stop of stops) {
        stop?.();
      }
    };
  }, [authority, id, generation, ofResources]);
  return offers;
}

const same = (a: readonly ExtensionBinding[], b: readonly ExtensionBinding[]) =>
  a.length === b.length && a.every((binding, at) => binding === b[at]);
