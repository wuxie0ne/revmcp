import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  base: '/console/',
  plugins: [vue()],
  build: {
    assetsInlineLimit: 0,
    outDir: '../hub/internal/console/dist',
    emptyOutDir: true,
    target: 'es2022',
  },
})
