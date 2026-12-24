import { fileURLToPath } from 'node:url';

// Both the manager and builder-vite (including sb-vite-plugin-externals)
// read CACHE_DIR before .storybook/main.ts can redirect their writes.
process.env.CACHE_DIR = fileURLToPath(new URL('../.tool-cache/', import.meta.url));
await import('storybook/internal/bin/dispatcher');
