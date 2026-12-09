// Formatting shared by the energy pages (docs/modules/ENERGY.md).

export const selectClass = 'h-9 rounded-md border border-input bg-background px-2 text-sm';

/** A number in the interface's language: 1.234,5 in Italian. */
export function fmt(v: number | null | undefined, decimals = 1, lang = 'it'): string {
    if (v === null || v === undefined || !Number.isFinite(v)) return '—';
    return v.toLocaleString(lang === 'it' ? 'it-IT' : 'en-GB', { minimumFractionDigits: decimals, maximumFractionDigits: decimals });
}

/** Money to the cent. */
export function money(v: number | null | undefined, lang = 'it'): string {
    return v === null || v === undefined ? '—' : `€ ${fmt(v, 2, lang)}`;
}

/** The error message of an API answer. */
export function apiError(e: unknown): string {
    const r = (e as { response?: { data?: { error?: string } } })?.response;
    return r?.data?.error ?? (e instanceof Error ? e.message : String(e));
}
