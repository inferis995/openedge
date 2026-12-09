// The release this bundle was built from (docs/development/RELEASES.md). vite.config.ts
// replaces these at build time; under vitest, which does not load that
// config, they are undefined and the UI says "dev".
declare const __OPENEDGE_VERSION__: string | undefined;
declare const __OPENEDGE_COMMIT__: string | undefined;

export const UI_VERSION: string =
    typeof __OPENEDGE_VERSION__ === 'string' && __OPENEDGE_VERSION__ ? __OPENEDGE_VERSION__ : 'dev';

export const UI_COMMIT: string =
    typeof __OPENEDGE_COMMIT__ === 'string' ? __OPENEDGE_COMMIT__ : '';

/** What GET /api/system/version answers (internal/version.Info). */
export interface ServerVersion {
    version: string;
    commit?: string;
    build_date?: string;
    go_version: string;
    platform: string;
    release: boolean;
}

/** "3.21.0" or "3.21.0 (abc1234)" */
export function formatVersion(version: string, commit?: string): string {
    return commit ? `${version} (${commit.slice(0, 7)})` : version;
}
