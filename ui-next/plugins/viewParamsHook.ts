import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { createContext, useContext, useState } from 'react';

/** What the host lends the view drawn under it, of its own plugin's views. The functions are those of one showing of the view: they do nothing once it is over (the view's tab or window was hidden, the view was withdrawn or is gone). */
export type OwnView = {
  /** What the tab's address holds of the view, as written by anyone; none for a view that is not one of a sidebar, and where the address holds none. */
  readonly params: Readonly<Record<string, string>> | undefined;
  readonly setParams: (next: unknown, options?: unknown) => void;
  readonly openPage: (target: unknown, options?: unknown) => void;
};

/** Nothing anywhere but under a contributed view (`ExtensionView`). */
export const OwnViewContext = createContext<OwnView | null>(null);

const nothing = (): void => undefined;

/** `useViewParams` of the curated entry for one load of a contributor (`host/extensions/extensionRuntime.ts`). */
export function viewParamsHook(
  contributor: string,
  development: boolean,
): typeof Runtime.useViewParams {
  // The sets of names that this load has been told of, so that each is said once.
  const told = new Set<string>();
  // What `parse` makes of the parameters, which are handed to it as `unknown`: nothing where it cannot read them or throws.
  function readWith<T>(text: string, parse: (kept: unknown) => T | undefined): T | undefined {
    if (text === '') {
      return undefined;
    }

    const kept = JSON.parse(text) as Record<string, string>;
    let value: T | undefined;
    try {
      value = parse(kept);
    } catch {
      value = undefined;
    }

    if (value === undefined && development) {
      // The names and never the values: what a plugin wrote is in no log.
      const names = Object.keys(kept).join(', ');
      if (!told.has(names)) {
        told.add(names);
        console.warn(
          `[plugins] ${contributor}: a view's parameters (${names}) were dropped: parse did not read them.`,
        );
      }
    }

    return value;
  }

  return function useViewParams<T>(parse: (kept: unknown) => T | undefined) {
    const view = useContext(OwnViewContext);
    const text = view?.params === undefined ? '' : JSON.stringify(view.params);
    // `parse` answers once for what the address holds: a new object at each render would run every effect that depends on it.
    const [read, setRead] = useState(() => ({ text, value: readWith(text, parse) }));
    const now = read.text === text ? read : { text, value: readWith(text, parse) };
    if (now !== read) {
      setRead(now);
    }

    return [now.value, view?.setParams ?? nothing] as const;
  };
}

/** `useOpenPage` of the curated entry for a contributor. */
export const useOpenPage: typeof Runtime.useOpenPage = () =>
  useContext(OwnViewContext)?.openPage ?? nothing;
