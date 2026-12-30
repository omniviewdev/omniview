import { useLayoutEffect } from 'react';
import type { PageStartup } from './startup';

/** Takes `js.first.commit` in the window's first React commit (startup.ts): a layout effect in the root, which runs once that commit is in the DOM. */
export function StartupCommit({ startup }: { readonly startup: PageStartup | undefined }): null {
  useLayoutEffect(() => {
    startup?.mark('js.first.commit');
  }, [startup]);
  return null;
}
