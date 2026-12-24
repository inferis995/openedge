import i18n from '@/i18n';

/** A figure an expression gives, with the decimals a small one needs. */
export const formatFigure = (v: number | null | undefined): string =>
    v === null || v === undefined ? '–' : v.toLocaleString(i18n.language, { maximumFractionDigits: Math.abs(v) < 1 ? 6 : 3 });

/** When it was evaluated or changed: day, month and time to the second. */
export const formatMoment = (iso: string | null | undefined): string =>
    iso ? new Date(iso).toLocaleString(i18n.language, { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '–';

/** A length of time to read: "20 min", "1 h 30 min". `most`: only its largest parts. */
export function formatPeriod(ms: number, most = 4): string {
    const units = [['day', 86_400_000], ['hour', 3_600_000], ['minute', 60_000], ['second', 1000]] as const;
    const parts: string[] = [];
    let left = Math.max(0, ms);
    for (const [unit, size] of units) {
        const n = Math.floor(left / size);
        left -= n * size;
        if (n > 0) parts.push(n.toLocaleString(i18n.language, { style: 'unit', unit, unitDisplay: 'short' }));
    }
    return parts.slice(0, most).join(' ')
        || (ms / 1000).toLocaleString(i18n.language, { style: 'unit', unit: 'second', unitDisplay: 'short' });
}

/** How long ago: seconds only in the first minute, minutes only in the first day. */
export function formatSince(iso: string): string {
    const ms = Math.max(1000, Date.now() - new Date(iso).getTime());
    const step = ms < 60_000 ? 1000 : ms < 86_400_000 ? 60_000 : 3_600_000;
    return formatPeriod(Math.floor(ms / step) * step);
}
