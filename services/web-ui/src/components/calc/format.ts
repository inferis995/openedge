import i18n from '@/i18n';

/** A figure an expression gives, with the decimals a small one needs. */
export const formatFigure = (v: number | null | undefined): string =>
    v === null || v === undefined ? '–' : v.toLocaleString(i18n.language, { maximumFractionDigits: Math.abs(v) < 1 ? 6 : 3 });

/** When it was evaluated or changed: day, month and time to the second. */
export const formatMoment = (iso: string | null | undefined): string =>
    iso ? new Date(iso).toLocaleString(i18n.language, { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '–';
