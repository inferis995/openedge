// Small helpers of the Utility pages' forms.

/** Tag ids typed as "12, 13 14": the positive integers, once each. */
export function parseIds(s: string): number[] {
    const out: number[] = [];
    for (const part of s.split(/[\s,;]+/)) {
        const n = Number(part);
        if (part !== '' && Number.isInteger(n) && n > 0 && !out.includes(n)) out.push(n);
    }
    return out;
}

/** The API's error text, or the error's own. */
export function errorMessage(e: unknown): string {
    const resp = (e as { response?: { data?: { error?: string } } })?.response;
    if (resp?.data?.error) return resp.data.error;
    return e instanceof Error ? e.message : String(e);
}

/** A performance ratio (0-1) as a percentage, with a verdict: >= 0.8 good, >= 0.7 fair, below poor. */
export function prVerdict(pr: number | null | undefined, lang = 'it'): { pct: string; tone: 'good' | 'fair' | 'poor' | 'none' } {
    if (pr === null || pr === undefined || !Number.isFinite(pr) || pr <= 0) return { pct: '–', tone: 'none' };
    const tone = pr >= 0.8 ? 'good' : pr >= 0.7 ? 'fair' : 'poor';
    return { pct: (100 * pr).toLocaleString(lang, { minimumFractionDigits: 1, maximumFractionDigits: 1 }), tone };
}
