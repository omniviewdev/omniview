import type { AppearanceSnapshot } from '@omniviewdev/runtime/api';
import type { ThemeCatalogRead } from './themeCatalog';

export type ThemeBootData = {
  readonly appearance: AppearanceSnapshot;
  readonly catalog: ThemeCatalogRead;
  readonly paints?: Partial<Record<'fixed' | 'dark' | 'light' | 'dark-high' | 'light-high', unknown>>;
};

declare global {
  // eslint-disable-next-line @typescript-eslint/consistent-type-definitions -- augmenting the global Window takes an interface
  interface Window {
    __OMNIVIEW_THEME_BOOT__?: {
      readonly data?: ThemeBootData;
      readonly backdrop: string;
      readonly dispose: () => void;
    };
  }
}
