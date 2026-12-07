// IANA time zones for the organization's and the sites' time zone fields
// (organizations.timezone, sites.timezone). The server checks them again.

/** Whether the browser knows this IANA zone name. "Local" is not a place. */
export function isValidTimeZone(name: string): boolean {
    const n = name.trim();
    if (n === '' || n.toLowerCase() === 'local' || n.length > 64) return false;
    try {
        new Intl.DateTimeFormat('en', { timeZone: n });
        return true;
    } catch {
        return false;
    }
}

const COMMON = ['Europe/Rome', 'Europe/London', 'Europe/Paris', 'Europe/Berlin', 'Europe/Madrid', 'UTC'];

/** The zones to suggest: the common ones first, then the browser's full list. */
export function timeZoneNames(): string[] {
    let all: string[];
    try {
        const intl = Intl as unknown as { supportedValuesOf?: (k: string) => string[] };
        all = intl.supportedValuesOf?.('timeZone') ?? [];
    } catch {
        all = [];
    }
    return [...COMMON, ...all.filter((z) => !COMMON.includes(z))];
}
