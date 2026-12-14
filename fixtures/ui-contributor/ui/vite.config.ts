import { omniviewExtensionsV1 } from '@omniviewdev/vite-plugin';
import { defineConfig } from 'vite';

// The contributor is route-less: it has no page, so the packager writes only what it declares (`assets/extensions.v1.json`, `extensions.js` and `views.js`).
export default defineConfig({
  plugins: [omniviewExtensionsV1()],
  build: {
    outDir: process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY || 'dist',
    emptyOutDir: true,
    minify: false,
    reportCompressedSize: false,
  },
});
