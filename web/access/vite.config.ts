import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  base: '/access/',
  plugins: [react(), tailwindcss()],
  build: {
    outDir: '../../extensions/accessportal/webui/dist',
    emptyOutDir: true,
  },
  server: {
    proxy: {
      '/access/api': 'http://127.0.0.1:8317',
    },
  },
});
