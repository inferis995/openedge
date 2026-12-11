// Builds the service worker (src/pwa/sw.ts) after the app, with the list of
// the files it keeps for offline use (docs/modules/MOBILE.md).
//
// A plugin of our own rather than vite-plugin-pwa: what the worker does is
// small (an app-shell precache, push notifications, an update that waits for
// the user), and the Workbox build toolchain would bring a few hundred
// packages — some with open advisories — into every image build for it.
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import path from 'node:path';
import { build, type Plugin } from 'vite';

/** Files larger than this stay out of the precache (fetched when used). */
const MAX_PRECACHE_BYTES = 6 * 1024 * 1024;
/** Files never precached: the worker itself, source maps, the big product images. */
const SKIP = [/^sw\.js$/, /\.map$/, /^logo\.png$/, /^img\//, /^\.vite\//];

interface Entry {
    url: string;
    revision: string;
}

function walk(dir: string, base = dir): string[] {
    return readdirSync(dir).flatMap((name) => {
        const full = path.join(dir, name);
        return statSync(full).isDirectory() ? walk(full, base) : [path.relative(base, full).split(path.sep).join('/')];
    });
}

export function precacheManifest(outDir: string): Entry[] {
    return walk(outDir)
        .filter((f) => !SKIP.some((re) => re.test(f)))
        .filter((f) => statSync(path.join(outDir, f)).size <= MAX_PRECACHE_BYTES)
        .sort()
        .map((f) => ({
            url: '/' + f,
            revision: createHash('sha256').update(readFileSync(path.join(outDir, f))).digest('hex').slice(0, 16),
        }));
}

export function serviceWorker(): Plugin {
    let outDir = 'dist';
    let root = process.cwd();
    return {
        name: 'openedge-service-worker',
        apply: 'build',
        configResolved(cfg) {
            root = cfg.root;
            outDir = path.resolve(cfg.root, cfg.build.outDir);
        },
        async closeBundle() {
            const manifest = precacheManifest(outDir);
            const version = createHash('sha256')
                .update(manifest.map((e) => e.url + ':' + e.revision).join('\n'))
                .digest('hex')
                .slice(0, 12);
            await build({
                configFile: false,
                root,
                logLevel: 'warn',
                resolve: { alias: { '@': path.resolve(root, 'src') } },
                define: {
                    __PRECACHE_MANIFEST__: JSON.stringify(manifest),
                    __SW_VERSION__: JSON.stringify(version),
                },
                build: {
                    outDir,
                    emptyOutDir: false,
                    copyPublicDir: false,
                    target: 'es2017',
                    minify: true,
                    sourcemap: false,
                    lib: {
                        entry: path.resolve(root, 'src/pwa/sw.ts'),
                        formats: ['iife'],
                        name: 'openedgeSW',
                        fileName: () => 'sw.js',
                    },
                },
            });
        },
    };
}
