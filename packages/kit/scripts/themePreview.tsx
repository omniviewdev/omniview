/// <reference lib="es2024.promise" />

import '../src/styles/layers.css';
import '../src/styles/fonts.css';
import '../src/generated/tokens.css';
import '../src/styles/base.css';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { ThemeGallery, type ThemeGalleryDefinition } from '../src/components/ThemeGallery';

const mount = document.getElementById('preview')!;
const root = createRoot(mount);
let generation = 0;

// The CLI calls this fixed function with a compiled definition as a JSON argument.
Object.assign(globalThis, {
  async renderOmniviewThemeGallery(definition: ThemeGalleryDefinition) {
    flushSync(() => root.render(<ThemeGallery key={generation++} definition={definition} />));
    const gallery = mount.firstElementChild!;
    // Flush layout before waiting for the requested faces and the graph's resize/paint.
    gallery.getBoundingClientRect();
    await document.fonts.ready;
    const { promise, resolve } = Promise.withResolvers<void>();
    requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
    await promise;
    const { width, height } = gallery.getBoundingClientRect();
    return { width: Math.ceil(width), height: Math.ceil(height) };
  },
});
