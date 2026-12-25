/**
 * A part of the app that loads when it is first needed, and can be asked for again after it failed. An engine keeps a module that failed for its address: WebKit, the native app's engine, never requests it again, not even
 * after the window is loaded anew. So an ask that follows a failure asks for the same file under a new address. The window is never reloaded for it, which would drop what is typed elsewhere in it.
 */
export function lazyPart<M>(load: () => Promise<M>, importFrom: (address: string) => Promise<unknown> = fromHere): () => Promise<M> {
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
      return (written.member === undefined ? chunk : (chunk as Record<string, unknown>)[written.member]) as M;
    }
  };

  return async () => {
    part ??= (failures === 0 ? load() : again()).catch((error: unknown) => {
      part = undefined;
      failures += 1;
      throw error;
    });
    return part;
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
function addressIn(loader: string): { readonly address: string; readonly member: string | undefined } | undefined {
  const found = /import\(\s*["'`]([^"'`?]+\.js)["'`]\s*\)(?:\s*\.then\(\s*\(?([\w$]+)\)?\s*=>\s*\2\.([\w$]+)\s*\))?/.exec(loader);
  return found === null ? undefined : { address: found[1]!, member: found[3] };
}
