import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// En desarrollo el visor corre en :5173 y proxea /api y /ws al servidor Go (:8080).
// En producción `npm run build` genera viewer/dist y el servidor lo sirve con -static.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
      '/ws': {
        target: 'ws://127.0.0.1:8080',
        ws: true,
        changeOrigin: true,
      },
    },
  },
});
