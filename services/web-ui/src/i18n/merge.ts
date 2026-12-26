// Page-specific strings live in locales/<lang>/<page>.json, one file per page
// or group of pages, each under its own top-level key. The shared strings
// (common, nav, errors…) stay in locales/<lang>.json. Splitting them keeps a
// change to one page from touching — and conflicting with — every other.
export type Tree = { [k: string]: string | Tree };
export type PageFiles = Record<string, { default: Tree }>;

export function mergePages(base: Tree, pages: PageFiles): Tree {
    const out: Tree = { ...base };
    for (const [path, mod] of Object.entries(pages)) {
        for (const [key, value] of Object.entries(mod.default)) {
            if (key in out) {
                throw new Error(`i18n: "${key}" in ${path} is already defined elsewhere`);
            }
            out[key] = value;
        }
    }
    return out;
}
