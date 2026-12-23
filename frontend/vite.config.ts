import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

// El navegador habla solo con Vite, que reenvía /api: sin CORS en desarrollo.
// `make frontend-dev` exporta .env, así que un API_PORT propio se respeta.
const apiPort = process.env.API_PORT ?? '8080';

// https://vite.dev/config/ — la sección `test` configura Vitest.
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: { '/api': `http://127.0.0.1:${apiPort}` },
  },
  test: {
    setupFiles: ['./src/test/setup.ts'],
    environment: 'jsdom',
  },
});
