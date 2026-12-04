import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import path from 'node:path';
import { defineConfig } from 'vite';

export default defineConfig({
  base: './',
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      '@agentc/protocol': path.resolve(__dirname, '../protocol/src/index.ts'),
      '@agentc/client-core': path.resolve(__dirname, '../client-core/src/index.ts'),
    },
  },
  server: {
    port: 5173,
    strictPort: true,
  },
  build: {
    // The app runs in the Chromium that Electron brings and nowhere else. (noVNC, the remote desktop's
    // client, waits at the top of a module for the browser to say what video it decodes: that needs a
    // target that knows such a wait.)
    target: 'chrome130',
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: true,
  },
});
