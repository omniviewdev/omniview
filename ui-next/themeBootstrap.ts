import { tokenVar } from '@omniviewdev/kit';
import { WindowClient, type AppearanceSnapshot } from '@omniviewdev/runtime/api';
import { isNativeWindow } from './shell/core/native';
import { preloadThemeCatalog, type ThemeCatalogSeed } from './themeCatalog';
import type {} from './themeBootData';

export type FirstPaint = {
  readonly appearance?: AppearanceSnapshot;
  readonly catalog?: ThemeCatalogSeed;
  readonly handoff: () => void;
};

export function prepareFirstPaint(container: HTMLElement): FirstPaint {
  let initial = window.__OMNIVIEW_THEME_BOOT__;
  const data = initial?.data;
  const native = isNativeWindow();
  // Only a caller-bound appearance read can confirm that native backing can
  // show through. The first themed surface is always opaque.
  const appearance = data && {
    ...data.appearance,
    material: { ...data.appearance.material, effective: 'opaque' },
  };
  const catalog = data?.catalog && preloadThemeCatalog(data.catalog, document);
  let released = false;
  return {
    ...(appearance && { appearance }),
    ...(catalog && { catalog }),
    handoff() {
      if (released) {
        return;
      }

      released = true;
      const root = document.documentElement;
      const stagedBackdrop = native ? initial?.backdrop : undefined;
      initial?.dispose();
      initial = undefined;
      delete window.__OMNIVIEW_THEME_BOOT__;
      root.removeAttribute('data-ov-boot-pending');
      container.hidden = false;
      if (native) {
        // The provider's insertion effects already installed the current palette.
        // An ordered-out WKWebView may not run rAF; resolve style synchronously
        // and give Wails the same backplate color before it shows the window.
        const live = getComputedStyle(root)
          .getPropertyValue(tokenVar('--ov-bg-window').slice(4, -1))
          .trim();
        const backdrop = /^#[a-f\d]{6}(?:[a-f\d]{2})?$/i.test(live)
          ? live.slice(0, 7)
          : stagedBackdrop;
        if (backdrop) {
          void WindowClient.FirstPaintReady(backdrop).catch(() => {
            // A disconnected native window cannot receive the backdrop.
          });
        }
      }
    },
  };
}
