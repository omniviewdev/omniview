import type { FindingsHostV1, FindingsV1 } from '@omniviewdev/runtime/ui/v2';
import type * as ObjectFindings from './checks/objectFindings';
import type { HostProblems } from './problems/store';

// `ctx.findings`: what each plugin's pages read the findings of their own objects through. The handle answers for its own plugin alone. What reads them (`checks/objectFindings.ts`) is loaded by the first reader: the entry of the window holds none of it.

const LOADING: FindingsV1 = Object.freeze({ state: 'loading' });
const UNAVAILABLE: FindingsV1 = Object.freeze({ state: 'unavailable' });

/** The window's handles, one for each plugin, made on the first ask and given again as it was. */
export function pageFindingsOf(problems: HostProblems): (plugin: string) => FindingsHostV1 {
  const made = new Map<string, FindingsHostV1>();
  let reader: typeof ObjectFindings | undefined;
  let failed = false;
  return (plugin) => {
    let handle = made.get(plugin);
    if (handle === undefined) {
      const served = (pluginID: string): boolean => pluginID === plugin && problems.api !== undefined;
      handle = Object.freeze<FindingsHostV1>({
        subscribe: (object, listener) => {
          if (!served(object.pluginID)) {
            return () => undefined;
          }

          let stop: (() => void) | undefined;
          let gone = false;
          failed = false;
          import('./checks/objectFindings').then((loaded) => {
            reader = loaded;
            if (!gone) {
              stop = loaded.watchObject(problems, object, listener);
            }
          }, () => {
            // The next reader asks for the code again.
            failed = true;
            listener();
          });
          return () => {
            gone = true;
            stop?.();
          };
        },
        getSnapshot: (object) => (!served(object.pluginID) || failed ? UNAVAILABLE : reader?.objectSnapshot(problems, object) ?? LOADING),
      });
      made.set(plugin, handle);
    }

    return handle;
  };
}
