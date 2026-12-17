/// <reference types="vitest/config" />
import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { tanstackRouter } from '@tanstack/router-plugin/vite'
import { VitePWA } from 'vite-plugin-pwa'
import { fileURLToPath, URL } from 'node:url'

// The server `pnpm dev` talks to: CHRONICLE_API=http://127.0.0.1:8080 pnpm dev
const apiTarget = process.env.CHRONICLE_API ?? 'http://127.0.0.1:8097'

/**
 * Sonner adds its stylesheet with a <style> element when its module loads,
 * which the server's Content-Security-Policy refuses. The same CSS ships as a
 * file, which src/styles/index.css imports, so the call is taken out.
 */
function sonnerWithoutInlineStyle(): Plugin {
  return {
    name: 'sonner-without-inline-style',
    apply: 'build',
    transform(code, id) {
      if (!/\/sonner\/dist\/index\.m?js$/.test(id)) return
      const out = code.replace(/^__insertCSS\(/m, 'void (')
      if (out === code) this.error('sonner no longer calls __insertCSS; check how it adds its styles')
      return { code: out, map: null }
    },
  }
}

export default defineConfig({
  plugins: [
    tanstackRouter({ target: 'react', autoCodeSplitting: true, routesDirectory: './src/routes', generatedRouteTree: './src/routeTree.gen.ts' }),
    react(),
    tailwindcss(),
    sonnerWithoutInlineStyle(),
    VitePWA({
      // Hand-written worker (src/sw.ts); the plugin only injects the precache
      // manifest and writes manifest.webmanifest. Registration is in
      // src/lib/sw-register.ts (production builds only).
      strategies: 'injectManifest',
      srcDir: 'src',
      filename: 'sw.ts',
      injectRegister: false,
      registerType: 'prompt',
      injectManifest: {
        globPatterns: ['**/*.{js,css,html,svg,png,woff2}'],
        // Rarely needed font subsets stay out of the precache: the browser
        // only asks for them (unicode-range) when a page has such characters.
        globIgnores: ['**/*-{cyrillic,cyrillic-ext,greek,greek-ext,vietnamese}-wght-*.woff2'],
        maximumFileSizeToCacheInBytes: 3 * 1024 * 1024,
      },
      includeAssets: ['favicon.svg', 'icons/apple-touch-icon.png', 'icons/favicon-32.png'],
      manifest: {
        id: '/',
        name: 'Chronicle',
        short_name: 'Chronicle',
        description: 'Calendar aggregation with MCP policies and approvals',
        start_url: '/',
        scope: '/',
        display: 'standalone',
        orientation: 'any',
        theme_color: '#0C0E12',
        background_color: '#0C0E12',
        categories: ['productivity', 'utilities'],
        icons: [
          { src: '/icons/icon-192.png', sizes: '192x192', type: 'image/png', purpose: 'any' },
          { src: '/icons/icon-512.png', sizes: '512x512', type: 'image/png', purpose: 'any' },
          { src: '/icons/maskable-512.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' },
        ],
      },
      devOptions: { enabled: false },
    }),
  ],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  build: {
    outDir: '../internal/webui/dist',
    emptyOutDir: true,
    sourcemap: false,
    chunkSizeWarningLimit: 1200,
    // Never inline assets as data: URIs; the server's policy allows fonts from 'self' only.
    assetsInlineLimit: 0,
  },
  server: {
    port: 5173,
    // Everything the Go server answers besides the interface.
    proxy: Object.fromEntries(
      ['/api', '/mcp', '/agent', '/hooks', '/terralink', '/.well-known', '/healthz', '/readyz', '/metrics'].map((p) => [p, { target: apiTarget, changeOrigin: false }]),
    ),
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
    css: false,
    testTimeout: 15_000,
  },
})
