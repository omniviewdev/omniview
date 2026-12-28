import { useLayoutEffect, useRef, useState } from 'react';

/** Keep the same iframe in the document. Moving it to a portal would reload the running example and lose edits. */
export function useFullPreview() {
  const stage = useRef<HTMLDivElement>(null);
  const [inlineHeight, setInlineHeight] = useState<number>();
  const full = inlineHeight !== undefined;

  useLayoutEffect(() => {
    const element = stage.current;
    if (!full || !element) return;
    const toggle = element.querySelector<HTMLButtonElement>('[data-full-preview]')!;
    const frame = element.querySelector('iframe')!;
    // Isolate this branch of the app, not Kit's top-layer menus. Restore only nodes we changed.
    const background: HTMLElement[] = [];
    for (
      let current: HTMLElement = element;
      current.parentElement && current.id !== 'root';
      current = current.parentElement
    ) {
      for (const sibling of current.parentElement.children) {
        if (sibling !== current && sibling instanceof HTMLElement && !sibling.inert) {
          sibling.inert = true;
          background.push(sibling);
        }
      }
    }
    toggle.focus({ preventScroll: true });
    const close = () => setInlineHeight(undefined);
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing || event.repeat)
        return;
      // A native dialog or popover inside the example gets the first Escape.
      if (event.view?.document.querySelector(':modal, :popover-open')) return;
      event.preventDefault();
      close();
    };
    const listen = () => frame.contentWindow?.addEventListener('keydown', onKey);
    listen();
    frame.addEventListener('load', listen);
    window.addEventListener('keydown', onKey);
    window.addEventListener('popstate', close);
    return () => {
      window.removeEventListener('popstate', close);
      window.removeEventListener('keydown', onKey);
      frame.removeEventListener('load', listen);
      frame.contentWindow?.removeEventListener('keydown', onKey);
      for (const sibling of background) sibling.inert = false;
      // React restores the previously focused frame at the end of this commit, after layout cleanup.
      queueMicrotask(() => toggle.focus({ preventScroll: true }));
    };
  }, [full]);

  return {
    stage,
    full,
    inlineHeight,
    toggle: () => setInlineHeight(full ? undefined : stage.current?.offsetHeight),
  };
}
