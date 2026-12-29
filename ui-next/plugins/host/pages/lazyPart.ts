import { isNativeWindow } from '../../../shell/core/native';

// What each part's loader has brought.
const here = new WeakMap<() => Promise<unknown>, unknown>();

/**
 * A part of the app that loads when it is first needed, and can be asked for again after it failed. An engine keeps a module that failed for its address: WebKit, the native app's engine, never requests it again, not even
 * after the window is loaded anew. So an ask that follows a failure asks for the same file under a new address. The window is never reloaded for it, which would drop what is typed elsewhere in it.
 */
export function lazyPart<M>(
  load: () => Promise<M>,
  importFrom: (address: string) => Promise<unknown> = fromHere,
): () => Promise<M> {
  let part: Promise<M> | undefined;
  let failures = 0;
  const written = addressIn(String(load));
  // The loader first: it brings the part's stylesheets too, and an engine may ask for the file again by itself.
  const again = async (): Promise<M> => {
    try {
      return await load();
    } catch (error) {
      if (written === undefined) {
        throw error;
      }

      const chunk = await importFrom(`${written.address}?retry=${String(failures)}`);
      return (
        written.member === undefined ? chunk : (chunk as Record<string, unknown>)[written.member]
      ) as M;
    }
  };

  const ask = async (): Promise<M> => {
    part ??= (failures === 0 ? load() : again()).then(
      (module) => {
        here.set(ask, module);
        return module;
      },
      (error: unknown) => {
        part = undefined;
        failures += 1;
        throw error;
      },
    );
    return part;
  };

  return ask;
}

/**
 * Reads parts before they are asked for. Only in the app's own window, which serves its files itself: a browser can be offline, and what a failed part imports is never requested again by WebKit, so a read ahead of its need
 * could lose a part that would have come later.
 */
export function readAhead(parts: ReadonlyArray<() => Promise<unknown>>): void {
  if (isNativeWindow()) {
    for (const load of parts) {
      load().catch(() => undefined);
    }
  }
}

/**
 * The loader that `lazy` draws a part's component by. React holds what follows a fallback back for up to 300 ms, so a part that is already here is handed over in the same call, with no fallback before it.
 * With no `failed` to draw in its place, a part that cannot be loaded is its boundary's.
 */
export function componentOf<M, C>(
  load: () => Promise<M>,
  member: (module: M) => C,
  failed?: C,
): () => Promise<{ default: C }> {
  const of = (module: M) => ({ default: member(module) });
  const lost = (error: unknown) => {
    if (failed === undefined) {
      throw error;
    }

    return { default: failed };
  };
  // oxlint-disable-next-line typescript/promise-function-async -- an async function would answer in a later turn, which a part that is here is spared
  return () => {
    if (here.has(load)) {
      let component: { default: C };
      try {
        component = of(here.get(load) as M);
      } catch (error) {
        component = lost(error);
      }

      // React reads a thenable that answers inside `then` without suspending.
      const answered = {
        then: (answer: (value: { default: C }) => void) => {
          answer(component);
        },
      };
      return answered as Promise<{ default: C }>;
    }

    return load().then(of).catch(lost);
  };
}

/** The chunks of a build stand beside each other, so an address a loader was written with is one from here too. */
async function fromHere(address: string): Promise<unknown> {
  return import(/* @vite-ignore */ new URL(address, import.meta.url).href);
}

/**
 * What a build writes into a loader: the chunk's own hashed file name, and the member of the chunk where it holds more than this one module (`import("./edit-1a.js").then(t=>t.e)`). Nothing in development, where the
 * loader names a source file.
 */
function addressIn(
  loader: string,
): { readonly address: string; readonly member: string | undefined } | undefined {
  const found =
    /import\(\s*["'`]([^"'`?]+\.js)["'`]\s*\)(?:\s*\.then\(\s*\(?([\w$]+)\)?\s*=>\s*\2\.([\w$]+)\s*\))?/.exec(
      loader,
    );
  return found === null ? undefined : { address: found[1], member: found[3] };
}
