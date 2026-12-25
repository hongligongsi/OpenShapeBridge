import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// 开发模式下把 /api 代理到本地后端；生产模式由 Express 同源托管 dist。
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    strictPort: false,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:5178',
        changeOrigin: false,
      },
    },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
    target: 'es2022',
  },
});
