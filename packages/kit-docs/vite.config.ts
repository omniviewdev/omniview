import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';

export default defineConfig({
  build: {
    // The app finds the site root as the directory above its own chunks (src/site.ts), and scripts/routes.ts writes route pages that
    // reach them as `../assets/…`: the chunks stay directly in `assets/`.
    assetsDir: 'assets',
    rolldownOptions: {
      input: {
        docs: fileURLToPath(new URL('./index.html', import.meta.url)),
        frame: fileURLToPath(new URL('./frame.html', import.meta.url)),
      },
    },
  },
});
