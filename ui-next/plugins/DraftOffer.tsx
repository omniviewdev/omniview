import { Button } from '@omniviewdev/kit';
import { useCallback, useContext, useMemo, useSyncExternalStore, type ReactNode } from 'react';
import { anyKept, dropDrafts, watchKept, type Kept } from '../shell/core/keptDrafts';
import { DraftPlace } from './draftPlace';

/** What a contributed view keeps is its contribution's, at the place it is drawn in. */
export function DraftOffer({
  offer,
  children,
}: {
  readonly offer: string;
  readonly children: ReactNode;
}) {
  const outer = useContext(DraftPlace);
  const value = useMemo(
    () => ({
      tab: undefined,
      page: '',
      owner: '',
      connection: undefined,
      where: () => undefined,
      ...outer,
      offer,
    }),
    [outer, offer],
  );
  return <DraftPlace value={value}>{children}</DraftPlace>;
}

/** On the notice of a view or a page that failed: what is kept for it here comes back with the next try, and may be what it fails on. What was typed at another place stays. */
export function DiscardTyped({
  plugin,
  offer,
}: {
  readonly plugin: string;
  readonly offer: string | undefined;
}) {
  const place = useContext(DraftPlace);
  const tab = place?.tab;
  const page = place?.page ?? '';
  const own = useCallback(
    (draft: Kept) =>
      draft.tab === tab && draft.page === page && draft.plugin === plugin && draft.offer === offer,
    [tab, page, plugin, offer],
  );
  return useSyncExternalStore(watchKept, () => anyKept(own)) ? (
    <Button
      size="compact"
      onClick={() => {
        dropDrafts(own);
      }}
    >
      Discard what was typed
    </Button>
  ) : null;
}
