import { useEffect, useRef } from 'react';
import { useNotices } from '../notices/context';

// What stands where a part of the page that is a chunk of its own did not arrive: the person asked for something, or a plugin's actions belong there, and nothing is drawn.

export function NotLoaded({ then }: { readonly then?: (() => void) | undefined }) {
  const { store } = useNotices();
  const latest = useRef(then);
  useEffect(() => {
    store.notify({
      severity: 'error',
      title: 'Part of the Plugins page didn’t load',
      detail: 'Reload the window and try again.',
    });
    latest.current?.();
  }, [store]);
  return null;
}
