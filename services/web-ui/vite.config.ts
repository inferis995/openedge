import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import path from 'path'
import { serviceWorker } from './vite-sw-plugin.ts'

const VENDOR_CHUNKS: Record<string, string[]> = {
    vendor: ['react', 'react-dom', 'scheduler'],
    // Not the chart libraries: only the pages with a chart download them, and a
    // chunk of their own would take in helpers that every page needs.
    ui: ['@radix-ui/react-dialog', '@radix-ui/react-select', '@radix-ui/react-tabs'],
}

// https://vite.dev/config/
// The release this bundle belongs to (docs/development/RELEASES.md). The web-ui
// Dockerfile sets these from build.yml's build arguments; a local build says
// "dev". Shown on the Settings page next to the server's version.
const UI_VERSION = (process.env.OPENEDGE_UI_VERSION || 'dev').replace(/^v/, '')
const UI_COMMIT = process.env.OPENEDGE_UI_COMMIT || ''

export default defineConfig({
    // The service worker of the installable app (docs/modules/MOBILE.md), built
    // after the bundle with the list of its files.
    plugins: [react(), serviceWorker()],
    define: {
        __OPENEDGE_VERSION__: JSON.stringify(UI_VERSION),
        __OPENEDGE_COMMIT__: JSON.stringify(UI_COMMIT),
    },
    resolve: {
        alias: {
            "@": path.resolve(__dirname, "./src"),
        },
    },
    server: {
        host: '0.0.0.0', // Ensure binding to all interfaces for external access
        port: 3000,
        proxy: {
            '/api': {
                target: 'http://localhost:8081',
                changeOrigin: true,
                ws: true, // the live values
            },
        },
    },
    build: {
        target: 'es2015',
        chunkSizeWarningLimit: 1500,
        rollupOptions: {
            output: {
                // Libraries that change rarely, in chunks of their own so a new
                // release of the app does not make browsers download them again.
                // Rolldown (Vite 8) takes this as a function only.
                manualChunks(id: string) {
                    if (!id.includes('node_modules')) return undefined
                    for (const [chunk, pkgs] of Object.entries(VENDOR_CHUNKS)) {
                        if (pkgs.some(p => id.includes(`/node_modules/${p}/`))) return chunk
                    }
                    return undefined
                },
            },
        },
    }
})
