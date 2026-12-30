import { ForgetPageReads } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/actions/service';
import { placeOf as keyOfPlace } from '../../../shell/core/tabs/state';
import type { TabsStore } from '../../../shell/core/tabs/store';
import { objectReads } from '../../loader/objectReads';

/**
 * A yes to a read of one object stands while the page that has it does (the host's `read_yes.go`). A tab that closes, moves elsewhere or draws its page again ends
 * the window's yeses; showing another tab ends none. Which page read what is not known here, so any page that goes ends all.
 */
export function forgetReadsOfPagesLeft(
  tabs: Pick<TabsStore, 'getSnapshot' | 'subscribe'>,
  forget: () => Promise<unknown> = ForgetPageReads,
): () => void {
  let seen = tabs.getSnapshot().tabs;
  const placeOf = ({ id, location }: (typeof seen)[string]) =>
    `${id}\n${keyOfPlace(location)}\n${location.generation}`;
  return tabs.subscribe(() => {
    const { tabs: now } = tabs.getSnapshot();
    if (now === seen) {
      return;
    }

    const places = new Set(Object.values(now).map(placeOf));
    const left = Object.values(seen).some((tab) => !places.has(placeOf(tab)));
    seen = now;
    if (left && objectReads.asked) {
      objectReads.asked = false;
      // A call that fails leaves the yes to its ten minutes.
      void forget().catch(() => undefined);
    }
  });
}
