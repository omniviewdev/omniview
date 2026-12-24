import type { FindingsHostV1, FindingsV1 } from '@omniviewdev/runtime/ui/v2';
import type * as ObjectFindings from './checks/objectFindings';
import type { HostProblems } from './problems/store';

// `ctx.findings`: what each plugin's pages read the findings of their own objects through. The handle answers for its own plugin alone. What reads them (`checks/objectFindings.ts`) is loaded by the first reader: the entry of the window holds none of it, and a reader is told `loading` until it has come, `unavailable` where it cannot.

const LOADING: FindingsV1 = { state: 'loading' };

/** The window's handles, one for each plugin, made on the first ask and given again as it was. */
export function pageFindingsOf(problems: HostProblems): (plugin: string) => FindingsHostV1 {
  const made = new Map<string, FindingsHostV1>();
  let reader: typeof ObjectFindings | undefined;
  // What a reader is told until the code has come.
  let waiting = LOADING;
  return (plugin) => made.get(plugin) ?? made.set(plugin, {
    subscribe: (target, listener) => {
      let stop: (() => void) | undefined;
      let gone = false;
      // Code that did not come is asked for again by the next reader.
      waiting = LOADING;
      import('./checks/objectFindings').then((loaded) => {
        reader = loaded;
        if (!gone) {
          stop = loaded.watchObject(problems, plugin, target, listener);
        }
      }, () => {
        waiting = { state: 'unavailable' };
        listener();
      });
      return () => {
        gone = true;
        stop?.();
      };
    },
    getSnapshot: (target) => reader?.objectSnapshot(problems, plugin, target) ?? waiting,
  }).get(plugin)!;
}
