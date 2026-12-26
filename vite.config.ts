import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

/**
 * Vite 只负责前端这一侧：开发服务器 + 生产构建。
 *
 * 开发模式（npm run dev）下页面跑在 5173，后端（Go 版或 Node 回退版）跑在 5178，
 * 浏览器的同源策略不允许页面直接跨端口请求，所以这里把 /api 代理到后端——
 * 页面看到的所有请求仍然是同源的，与生产环境的形态一致。
 * changeOrigin: false 刻意不改写 Host 头：后端有 Host 白名单校验（只放行 127.0.0.1 / localhost），
 * 改写成目标地址反而可能被拦。
 *
 * 生产模式不经过 Vite：构建产物 dist/ 由后端同源托管——Go 版通过 go:embed 把它内嵌进二进制
 * （见 go-backend/internal/server/webassets.go），Node 回退版直接读磁盘。
 *
 * 构建目标 es2022、不出 sourcemap：面向现代浏览器，产物体积优先；需要调试时用开发模式。
 */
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
