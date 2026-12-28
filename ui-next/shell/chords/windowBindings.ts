import { setEditorAppChords } from '@omniviewdev/kit';
import { useLayoutEffect } from 'react';
import { platformOf } from '../core/chords';
import { isNativeWindow } from '../core/native';
import { createHostDocument, runtimeHostDocumentClient } from '../settings/hostDocument';
import {
  createKeymapBindings,
  installKeymap,
  KEYMAP_DOCUMENT,
  keymapOf,
  watchKeymap,
  type KeymapBindings,
} from './bindings';

// The store of a person's bindings that a window of this page uses, and the one place a window makes it its keymap. Every window the app has (the workspace, the Settings window) is its own page with its own `window`, so each has a store
// of its own over the host's category `keymap`: a change made in one reaches the others through the host's `settings/changed`, as any other document does (`../settings/hostDocument.ts`).

const windowBindings = new WeakMap<Window, KeymapBindings>();

/** The store `keymapBindingsOf` made for a window, and what it made it for. A running window keeps its platform and its kind, so one store serves it; a test that changes either gets a store of its own. */
const madeBindings = new WeakMap<
  Window,
  {
    readonly bindings: KeymapBindings;
    readonly platform: 'mac' | 'other';
    readonly nativeWindow: boolean;
  }
>();

/** Gives the window the store it uses, instead of the one over the host's settings that `keymapBindingsOf` makes: a test's, over memory. */
export function provideKeymapBindings(scope: Window, bindings: KeymapBindings | undefined): void {
  if (bindings === undefined) {
    windowBindings.delete(scope);
  } else {
    windowBindings.set(scope, bindings);
  }
}

/**
 * The window's one store of a person's bindings. Only asks: the window installs it as its keymap once, where it starts (`useInstalledKeymap`), so a page or a hook that reads the store never takes the keymap
 * away from the window when it goes.
 */
export function keymapBindingsOf(scope: Window): KeymapBindings {
  const existing = windowBindings.get(scope);
  if (existing !== undefined) {
    return existing;
  }

  const platform = platformOf(scope.navigator);
  const nativeWindow = isNativeWindow(scope);
  const made = madeBindings.get(scope);
  if (made?.platform === platform && made.nativeWindow === nativeWindow) {
    return made.bindings;
  }

  const created = createKeymapBindings(
    createHostDocument(runtimeHostDocumentClient(), KEYMAP_DOCUMENT),
    { platform, nativeWindow },
  );
  madeBindings.set(scope, { bindings: created, platform, nativeWindow });
  return created;
}

/** What a window does where it starts: its store is its keymap, so its own chords follow the person's bindings, for as long as the component that calls this is mounted. Answers the store. */
export function useInstalledKeymap(): KeymapBindings {
  const bindings = keymapBindingsOf(window);
  useLayoutEffect(() => {
    const uninstall = installKeymap(window, bindings);
    // The editors are told the application's chords, so that their engine holds nothing on them, now and as the person changes one.
    const tell = () => {
      setEditorAppChords(keymapOf(window).editorChords());
    };

    const unwatch = watchKeymap(window, tell);
    tell();
    return () => {
      unwatch();
      uninstall();
    };
  }, [bindings]);
  return bindings;
}
