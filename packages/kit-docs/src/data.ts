import { useEffect, useMemo, useState } from 'react';
import type { PartFile } from '../scripts/partFile';
import { siteURL } from './site';

export type Loaded<T> = { data: T } | { error: true };

/**
 * The JSON at `url`, once it is there: `undefined` while it is on its way (and for no `url`), and never what an earlier `url` gave.
 * `fresh` asks the browser to check with the host whether its copy is still the latest, for the file that every other URL is read from.
 */
export function useJSON<T>(
  url: string | undefined,
  { fresh = false }: { fresh?: boolean } = {},
): Loaded<T> | undefined {
  const [result, setResult] = useState<{ url: string; loaded: Loaded<T> }>();
  useEffect(() => {
    if (!url) return;
    const controller = new AbortController();
    fetch(url, { signal: controller.signal, ...(fresh ? { cache: 'no-cache' } : {}) })
      .then((response) => {
        if (!response.ok) throw new Error(`HTTP ${response.status}`);
        return response.json() as Promise<T>;
      })
      .then(
        (data) => {
          if (!controller.signal.aborted) setResult({ url, loaded: { data } });
        },
        () => {
          if (!controller.signal.aborted) setResult({ url, loaded: { error: true } });
        },
      );
    return () => controller.abort();
  }, [url, fresh]);
  return result && result.url === url ? result.loaded : undefined;
}

/**
 * A file the generator wrote for one page (`parts/<Part>.json`, `foundations/tokens.json`), so that a visit reads what it shows and no more. The address
 * carries the revision, so that a copy the browser kept of an older build is never read with a newer `nav.json`.
 */
export function usePageData<T>(file: string | undefined, revision: string): Loaded<T> | undefined {
  const url = useMemo(() => {
    if (!file || !revision) return undefined;
    const address = siteURL(file);
    address.searchParams.set('v', revision);
    return address.href;
  }, [file, revision]);
  return useJSON<T>(url);
}

/** What a part's page shows beyond the sidebar's entry: its examples, props, tokens and advice. */
export const usePartFile = (part: string | undefined, revision: string) =>
  usePageData<PartFile>(part && `parts/${part}.json`, revision);
