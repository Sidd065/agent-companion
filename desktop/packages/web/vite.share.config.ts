import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import path from 'node:path';
import { defineConfig } from 'vite';

/**
 * The page a share link opens in a browser (share.html, src/share).
 *
 * A build of its own: the daemon carries it inside its binary and serves it at /s/<link>, with its files
 * under /s/a/ (scripts/build-share-page.sh puts them there). Everything is addressed relative to the page, and
 * nothing is loaded from anywhere else.
 */
export default defineConfig({
  base: './',
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      '@agentc/protocol': path.resolve(__dirname, '../protocol/src/index.ts'),
      '@agentc/client-core': path.resolve(__dirname, '../client-core/src/index.ts'),
    },
  },
  build: {
    outDir: 'dist-share',
    emptyOutDir: true,
    sourcemap: false,
    assetsDir: 'a',
    rollupOptions: { input: path.resolve(__dirname, 'share.html') },
  },
});
