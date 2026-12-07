// Pure helpers the vertical pages share.

/** A period of days [from, to) as people say it: "1–31 dic 2026" (the end is exclusive). */
export function periodText(p: { from: string; to: string }, lang: string): string {
    const locale = lang.startsWith('en') ? 'en-GB' : 'it-IT';
    const from = new Date(`${p.from}T00:00:00`);
    const last = new Date(`${p.to}T00:00:00`);
    last.setDate(last.getDate() - 1);
    if (Number.isNaN(from.getTime()) || Number.isNaN(last.getTime())) return '';
    const fmt = (d: Date, o: Intl.DateTimeFormatOptions) => d.toLocaleDateString(locale, o);
    if (last <= from) return fmt(from, { day: 'numeric', month: 'short', year: 'numeric' });
    const sameYear = from.getFullYear() === last.getFullYear();
    return `${fmt(from, sameYear ? { day: 'numeric', month: 'short' } : { day: 'numeric', month: 'short', year: 'numeric' })} – ${fmt(last, { day: 'numeric', month: 'short', year: 'numeric' })}`;
}

/** The last `days` days, as the API's from (ISO). */
export function daysAgoIso(days: number, now = Date.now()): string {
    return new Date(now - days * 86_400_000).toISOString();
}
