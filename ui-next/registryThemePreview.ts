import { ThemeCatalog, type ThemeCatalogTheme, type ThemeScheme } from '@omniviewdev/kit';
import type { CompileThemeFamily } from '@omniviewdev/kit/theme';
import { Events } from '@omniviewdev/runtime/runtime';
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';

// An installable plugin ID cannot contain NUL. Preview selectors must never
// collide with the saved or installed version of the same release.
const owner = '\0registry-preview';

type Preview = {
  readonly key: string;
  readonly catalog: ThemeCatalog;
  readonly variants: readonly ThemeCatalogTheme[];
  readonly variant: ThemeCatalogTheme;
};

type Read = (signal: AbortSignal) => Promise<readonly CompileThemeFamily[]>;
type Preference = { readonly scheme: ThemeScheme; readonly highContrast: boolean };

export type RegistryThemePreviewSession = {
  readonly current: Preview | undefined;
  readonly tryTheme: (
    key: string,
    preference: Preference,
    signal: AbortSignal,
    read: Read,
  ) => Promise<void>;
  readonly chooseVariant: (key: string, id: string) => void;
  readonly close: () => void;
};

export class RegistryThemeAdmissionError extends Error {}

export const RegistryThemePreviewContext = createContext<RegistryThemePreviewSession | undefined>(
  undefined,
);
export const useRegistryThemePreview = () => useContext(RegistryThemePreviewContext);

export function useRegistryThemeSession(): RegistryThemePreviewSession {
  const [current, setCurrent] = useState<Preview>();
  const request = useRef<AbortController | undefined>(undefined);
  const ownedCatalog = useRef<ThemeCatalog | undefined>(undefined);

  const discard = useCallback(() => {
    request.current?.abort();
    request.current = undefined;
    ownedCatalog.current?.replace(owner, []);
    ownedCatalog.current = undefined;
  }, []);
  useLayoutEffect(() => discard, [discard]);

  const close = useCallback(() => {
    discard();
    setCurrent(undefined);
  }, [discard]);
  useEffect(() => Events.On('plugin/registries_changed', close), [close]);

  const tryTheme = useCallback(
    async (key: string, preference: Preference, caller: AbortSignal, read: Read) => {
      close();
      const pending = new AbortController();
      request.current = pending;
      const signal = AbortSignal.any([caller, pending.signal]);
      try {
        const families = await read(signal);
        if (signal.aborted) {
          return;
        }

        const catalog = new ThemeCatalog();
        const { admitted, refusals } = catalog.replace(owner, families);
        if (!admitted.size || refusals.length) {
          catalog.replace(owner, []);
          throw new RegistryThemeAdmissionError();
        }

        const variants = catalog.getSnapshot().filter(({ id }) => admitted.has(id));
        const contrast = preference.highContrast ? 'high' : 'normal';
        const variant =
          variants.find(
            (option) => option.scheme === preference.scheme && option.contrast === contrast,
          ) ??
          variants.find((option) => option.scheme === preference.scheme) ??
          variants.find((option) => option.contrast === contrast) ??
          variants[0];
        ownedCatalog.current = catalog;
        setCurrent({ key, catalog, variants, variant });
      } catch (error) {
        if (!signal.aborted) {
          throw error;
        }
      } finally {
        if (request.current === pending) {
          request.current = undefined;
        }
      }
    },
    [close],
  );

  const chooseVariant = useCallback((key: string, id: string) => {
    setCurrent((preview) => {
      if (preview?.key !== key || preview.variant.id === id) {
        return preview;
      }

      const variant = preview.variants.find((option) => option.id === id);
      return variant ? { ...preview, variant } : preview;
    });
  }, []);

  return useMemo(
    () => ({ current, tryTheme, chooseVariant, close }),
    [current, tryTheme, chooseVariant, close],
  );
}
