import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// Where `npm run dev` finds the Go server.
const backend = process.env.BACKEND_URL ?? 'http://localhost:8080';

export default defineConfig({
  plugins: [react()],
  server: {
    port: 3000,
    proxy: {
      '/api': {
        target: backend,
      },
    },
  },
});
