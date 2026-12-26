// The numbers a person types in a field, and how a field shows one.
import type { TFunction } from 'i18next';
import i18n from '@/i18n';

const italian = () => !!i18n.language?.startsWith('it');

const NUMBER = /^[+-]?(\d+[.,]?\d*|[.,]\d+)(e[+-]?\d+)?$/i;

/**
 * A number typed with a comma or a dot before its decimals: null for an empty
 * text, NaN for one that is not a number. So is one with the thousands
 * separator of the language: whoever types 10.000 in Italian may mean ten or
 * ten thousand, and the wrong one could reach a device.
 */
export function readNumber(text: string): number | null {
    const s = text.trim();
    if (!s) return null;
    const grouped = italian() ? /^[+-]?[1-9]\d{0,2}(\.\d{3})+$/ : /^[+-]?[1-9]\d{0,2}(,\d{3})+$/;
    const n = NUMBER.test(s) && !grouped.test(s) ? Number(s.replace(',', '.')) : NaN;
    return Number.isFinite(n) ? n : NaN;
}

/** The same, for who has no use for the difference: null for whatever is not a number. */
export function numberOrNull(text: string): number | null {
    const n = readNumber(text);
    return Number.isNaN(n) ? null : n;
}

/** Why a field does not take the text, for the line under it. */
export const numberError = (t: TFunction, text: string): string | undefined => (Number.isNaN(readNumber(text)) ? t('tags.problem.bad_number') : undefined);

/** A number as readNumber takes it back: every digit, the decimals after the language's own separator. */
export const numberText = (n: number): string => (italian() ? String(n).replace('.', ',') : String(n));
