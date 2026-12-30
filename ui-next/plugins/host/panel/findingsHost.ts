import type {
  ConnectionFindingsOfV1,
  FindingsHostV1,
  GraphResourceTarget,
} from '@omniviewdev/runtime/ui/v2';
import type { HostProblems } from '../../../shell/panel/problems/hostProblems';

// `ctx.findings`: what each plugin's pages read the findings of their own checks through. The handle answers for its own plugin alone. What reads them (`../checks/objectFindings.ts`, `../checks/connectionFindings.ts`) is loaded by the first reader: the entry of the window holds none of it, and nothing is known until it has come, `unavailable` where it cannot.

/** A handle's reads of one kind, through code that the first reader loads. */
function lazily<Module, Of, Answer>(
  load: () => Promise<Module>,
  watch: (loaded: Module, of: Of, listener: () => void) => () => void,
  snapshot: (loaded: Module, of: Of) => Answer | undefined,
) {
  let reader: Module | undefined;
  // What a reader is told of code that did not come.
  let failed: { readonly state: 'unavailable' } | undefined;
  return {
    subscribe: (of: Of, listener: () => void): (() => void) => {
      let stop: (() => void) | undefined;
      let gone = false;
      // Code that did not come is asked for again by the next reader.
      failed = undefined;
      load().then(
        (loaded) => {
          reader = loaded;
          if (!gone) {
            stop = watch(loaded, of, listener);
          }
        },
        () => {
          failed = { state: 'unavailable' };
          listener();
        },
      );
      return () => {
        gone = true;
        stop?.();
      };
    },
    getSnapshot: (of: Of): Answer | { readonly state: 'unavailable' } | undefined =>
      reader === undefined ? failed : (snapshot(reader, of) ?? failed),
  };
}

/** The window's handles, one for each plugin, made on the first ask and given again as it was. */
export function pageFindingsOf(problems: HostProblems): (plugin: string) => FindingsHostV1 {
  const made = new Map<string, FindingsHostV1>();
  return (plugin) =>
    made.get(plugin) ??
    made
      .set(plugin, {
        ...lazily(
          async () => import('../checks/objectFindings'),
          (reader, target: GraphResourceTarget, listener) =>
            reader.watchObject(problems, plugin, target, listener),
          (reader, target) => reader.objectSnapshot(problems, plugin, target),
        ),
        connection: lazily(
          async () => import('../checks/connectionFindings'),
          (reader, of: ConnectionFindingsOfV1, listener) =>
            reader.watchConnection(problems, plugin, of, listener),
          (reader, of) => reader.connectionSnapshot(problems, plugin, of),
        ),
      })
      .get(plugin)!;
}
