import type { TFunction } from 'i18next';
import i18n from '@/i18n';
import type { LiveValue } from '@/hooks/useRealtime';
import { valueLabel } from '@/lib/format';
import { numberText, readNumber } from '@/lib/numbers';
import { QUALITY_GOOD } from '@/lib/quality';
import { euRange } from '@/lib/tagScaling';
import type { Tag, WriteValue } from '@/types';
import { isInteger, isNumeric, valueProblem, type Problem } from '../tagFields';

// A tag's value as the plant shows it, and a value typed by a person as the
// device is to get it.

/**
 * How a value reads: its name when it has one, whole numbers for integers, the
 * tag's decimals for the others. useGrouping false next to a field: what is
 * read there can be typed back.
 */
export function formatTagValue(t: Tag, value: unknown, useGrouping?: false): string {
    if (value === null || value === undefined) return '–';
    const name = valueLabel(t.value_labels, value);
    if (name) return name;
    if (typeof value === 'boolean') return value ? 'On' : 'Off';
    if (t.data_type === 'BOOL' && (value === 0 || value === 1)) return value === 1 ? 'On' : 'Off';
    if (typeof value !== 'number') return String(value);
    // Always all of them: 2,20 under 2,15, not 2,2.
    const digits = isInteger(t.data_type) && !t.scaling_enabled ? 0 : t.eu_decimals ?? 2;
    return value.toLocaleString(i18n.language, { minimumFractionDigits: digits, maximumFractionDigits: digits, useGrouping });
}

/** The value a tag is forced to, kept as text, as a value of its type. */
const typed = (t: Tag, text: string): unknown => (t.data_type === 'BOOL' ? text === 'true' : isNumeric(t.data_type) ? Number(text) : text);

/** "Forced to 12.5 °C by Anna until 14:30". */
export function forcedText(t: TFunction, tag: Tag): string {
    const value = [formatTagValue(tag, typed(tag, tag.forced_value ?? '')), isNumeric(tag.data_type) ? tag.eu_unit : ''].filter(Boolean).join(' ');
    const until = tag.forced_until
        ? t('tagForce.until', { when: new Date(tag.forced_until).toLocaleString(i18n.language, { dateStyle: 'short', timeStyle: 'short' }) })
        : t('tagForce.until_removed');
    return [t('tagForce.note', { value }), tag.forced_by && t('tagForce.by', { who: tag.forced_by }), until].filter(Boolean).join(' ');
}

export const absoluteTime = (ms: number) =>
    new Date(ms).toLocaleString(i18n.language, { hour12: false, day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });

/** What may be written: the tag's limits, within what its conversion can turn back. */
export function writeRange(t: Tag): [number | null, number | null] {
    if (!isNumeric(t.data_type)) return [null, null];
    const [lo, hi] = t.scaling_enabled ? euRange(t) : [-Infinity, Infinity];
    const min = Math.max(lo, t.write_min ?? -Infinity), max = Math.min(hi, t.write_max ?? Infinity);
    return [Number.isFinite(min) ? min : null, Number.isFinite(max) ? max : null];
}

/** A limit as it can be typed back: with no thousands separator. */
export const shownLimit = (n: number) => n.toLocaleString(i18n.language, { maximumFractionDigits: 10, useGrouping: false });

/** The text of a field as a value of the tag, or what is wrong with it. */
export function parseValue(t: Tag, text: string, [min, max]: [number | null, number | null] = [null, null]): { value: WriteValue } | { problem: Problem } {
    if (t.data_type === 'STRING') return { value: text };
    if (t.data_type === 'BOOL') return text ? { value: text === 'true' } : { problem: { code: 'required' } };
    const n = readNumber(text);
    const problem = valueProblem({ name: 'eu_unit', group: 'writing', kind: isInteger(t.data_type) && !t.scaling_enabled ? 'integer' : 'number' }, n);
    if (problem || n === null) return { problem: problem ?? { code: 'required' } };
    if (min !== null && max !== null && (n < min || n > max)) return { problem: { code: 'out_of_limits', values: { min: shownLimit(min), max: shownLimit(max) } } };
    if (min !== null && n < min) return { problem: { code: 'too_low', values: { min: shownLimit(min) } } };
    if (max !== null && n > max) return { problem: { code: 'too_high', values: { max: shownLimit(max) } } };
    // A 64-bit counter has more digits than a number of the browser keeps.
    return { value: Number.isInteger(n) && !Number.isSafeInteger(n) ? text.trim().replace(',', '.') : n };
}

/**
 * A number as the device holds it, in as few digits as say it: 71.28872680664062,
 * a REAL, is 71.28873. One the conversion made loses only what its arithmetic
 * added, 6.265 and not 6.265000000000001. Never rounded to the tag's decimals:
 * sent back unchanged, 0.0034 would be written as 0.
 */
function exactNumber(t: Tag, n: number): number {
    if (Number.isInteger(n)) return n;
    if (t.scaling_enabled) return Number(n.toPrecision(12));
    for (let digits = 6; Math.fround(n) === n && digits <= 9; digits++) {
        const short = Number(n.toPrecision(digits));
        if (Math.fround(short) === n) return short;
    }
    return n;
}

/** A value to the last digit, where what is read is what gets written. */
export const exactText = (t: Tag, value: unknown): string =>
    typeof value === 'number' && !valueLabel(t.value_labels, value) ? numberText(exactNumber(t, value)) : formatTagValue(t, value, false);

/**
 * The value to start from: the opposite of a boolean, else the present one. A boolean nobody knows has no opposite:
 * On, ready to be sent, would start a machine that may be running.
 */
export function proposedValue(t: Tag, live: LiveValue | undefined): string {
    const value = live?.value;
    if (t.data_type === 'BOOL') return typeof value === 'boolean' && live?.quality === QUALITY_GOOD ? String(!value) : '';
    if (value === null || value === undefined) return '';
    if (typeof value !== 'number') return String(value);
    return numberText(exactNumber(t, value));
}

/** 90 is "1 min 30 s". */
export function formatDuration(seconds: number): string {
    const units: [string, number][] = [['d', 86400], ['h', 3600], ['min', 60], ['s', 1]];
    const out: string[] = [];
    let left = seconds;
    for (const [unit, size] of units) {
        const n = unit === 's' ? left : Math.floor(left / size);
        if (n > 0) out.push(`${n.toLocaleString(i18n.language, { maximumFractionDigits: 3 })} ${unit === 'd' && i18n.language.startsWith('it') ? 'g' : unit}`);
        left -= n * size;
    }
    return out.join(' ') || '0 s';
}
