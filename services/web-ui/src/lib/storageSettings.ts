import type { TFunction } from 'i18next';
import type { StorageChange, StorageMode, TagStorage } from '@/api/history';
import type { Tag } from '@/types';
import { formatDuration, formatLocale, formatNumber, withUnit } from '@/lib/historyFormat';

/**
 * How a tag is stored, in words, and what it makes: the same sentences and
 * sums on the storage page and in the form of a tag.
 */

export type StorageValue = Pick<TagStorage, 'historize' | 'mode' | 'deadband' | 'min_interval_ms' | 'max_interval_s' | 'trend_line'>;
/** What is being changed; of several tags at once, what is left out stays as it is in each. */
export type StorageDraft = Partial<StorageValue>;
type TagKind = Pick<TagStorage, 'data_type' | 'unit'>;

type Translate = TFunction;

/** As internal/models/historize.go. */
export const MAX_MIN_INTERVAL_MS = 86_400_000;
export const MAX_MAX_INTERVAL_S = 31_536_000;
export const DEFAULT_MAX_INTERVAL_S = 600;

export const NEW_TAG_STORAGE: StorageValue = {
    historize: true, mode: 'change', deadband: 0, min_interval_ms: 0, max_interval_s: null, trend_line: 'auto',
};

type TagFields = Pick<Tag, 'historize' | 'historize_mode' | 'historize_deadband' | 'historize_min_interval_ms' | 'historize_max_interval_s' | 'trend_line'>;

/** The settings as the tags' own API names them. */
export const storageOfTag = (tag: Partial<TagFields>): StorageValue => ({
    historize: tag.historize ?? false,
    mode: tag.historize_mode ?? 'change',
    deadband: tag.historize_deadband ?? 0,
    min_interval_ms: tag.historize_min_interval_ms ?? 0,
    max_interval_s: tag.historize_max_interval_s ?? null,
    trend_line: tag.trend_line ?? 'auto',
});

export const tagFields = (v: StorageValue): TagFields => ({
    historize: v.historize, historize_mode: v.mode, historize_deadband: v.deadband,
    historize_min_interval_ms: v.min_interval_ms, historize_max_interval_s: v.max_interval_s, trend_line: v.trend_line,
});

/** A text or a state either changes or it does not: only a measure moves by an amount. */
export const hasDeadband = (tag: TagKind) => tag.data_type !== 'BOOL' && tag.data_type !== 'STRING';

/** A text is always held; a yes or no is never halfway. */
export const hasTrendLine = hasDeadband;

/** The units a length of time is written in, with their milliseconds. */
export const TIME_UNITS = { ms: 1, s: 1000, min: 60_000, h: 3_600_000, d: 86_400_000 } as const;
export type TimeUnit = keyof typeof TIME_UNITS;

/** 90 000 ms is 90 s, 120 000 ms is 2 min: the largest unit it is a whole number of. */
export function splitTime(ms: number, units: readonly TimeUnit[]): { n: number; unit: TimeUnit } {
    const unit = [...units].reverse().find((u) => ms >= TIME_UNITS[u] && ms % TIME_UNITS[u] === 0) ?? units[0];
    return { n: ms / TIME_UNITS[unit], unit };
}

/** "10 minuti", "1 ora"; what is not a whole number of a unit in short: "1 h 30 min". */
export function timeWords(ms: number, lang: string, t: Translate): string {
    const { n, unit } = splitTime(ms, ['ms', 's', 'min', 'h', 'd']);
    if ((unit === 's' || unit === 'min') && n > 120) return formatDuration(ms / 1000, lang);
    return t(`historyTools.time.${unit}`, { count: n, n: n.toLocaleString(formatLocale(lang)) });
}

/** "al secondo", "all'ora", or "ogni 5 secondi". */
function rate(ms: number, lang: string, t: Translate): string {
    const { n, unit } = splitTime(ms, ['ms', 's', 'min', 'h', 'd']);
    return n === 1 && unit !== 'ms' ? t(`historyStorage.words.once_${unit}`) : t('historyStorage.words.once_every', { time: timeWords(ms, lang, t) });
}

/** "ogni minuto", or "ogni 10 minuti". */
function every(ms: number, lang: string, t: Translate): string {
    const { n, unit } = splitTime(ms, ['ms', 's', 'min', 'h', 'd']);
    return n === 1 && unit !== 'ms' ? t(`historyStorage.words.every_${unit}`) : t('historyStorage.words.once_every', { time: timeWords(ms, lang, t) });
}

/** What the settings do, in a sentence or two. */
export function storageWords(v: StorageValue, tag: TagKind, defaultMaxS: number, lang: string, t: Translate): string {
    if (!v.historize) return t('historyStorage.words.off');
    const min = v.min_interval_ms;
    if (v.mode === 'interval') return min > 0 ? t('historyStorage.words.interval', { every: every(min, lang, t) }) : t('historyStorage.words.interval_missing');
    if (v.mode === 'all') return min > 0 ? t('historyStorage.words.all_at_most', { rate: rate(min, lang, t) }) : t('historyStorage.words.all');
    const parts = [hasDeadband(tag) && v.deadband > 0
        ? t('historyStorage.words.change_by', { amount: withUnit(formatNumber(v.deadband, decimalsIn(v.deadband), lang), tag.unit) })
        : t('historyStorage.words.change')];
    if (min > 0) parts.push(t('historyStorage.words.at_most', { rate: rate(min, lang, t) }));
    const max = v.max_interval_s ?? defaultMaxS;
    if (max > 0) parts.push(t('historyStorage.words.at_least', { every: every(max * 1000, lang, t) }));
    return `${parts.join(', ')}.${max > 0 ? '' : ` ${t('historyStorage.words.never_repeats')}`}`;
}

/** As many decimals as the number was written with. */
export const decimalsIn = (v: number) => Math.min(10, (/\.(\d+)$/.exec(v.toFixed(10).replace(/0+$/, ''))?.[1] ?? '').length);

export type StorageError = 'deadband' | 'interval_missing' | 'min_too_long' | 'max_range' | 'max_below_min';

/** What the server would refuse, or would not do what it says, by field. */
export function storageErrors(v: StorageDraft): Partial<Record<'deadband' | 'min_interval_ms' | 'max_interval_s', StorageError>> {
    const out: ReturnType<typeof storageErrors> = {};
    if (v.deadband !== undefined && !(v.deadband >= 0 && Number.isFinite(v.deadband))) out.deadband = 'deadband';
    if (v.min_interval_ms !== undefined) {
        if (!(v.min_interval_ms >= 0) || v.min_interval_ms > MAX_MIN_INTERVAL_MS) out.min_interval_ms = 'min_too_long';
    }
    if (v.mode === 'interval' && !out.min_interval_ms && !v.min_interval_ms) out.min_interval_ms = 'interval_missing';
    if (v.max_interval_s !== undefined && v.max_interval_s !== null) {
        if (!(v.max_interval_s >= 0) || v.max_interval_s > MAX_MAX_INTERVAL_S) out.max_interval_s = 'max_range';
        else if (v.max_interval_s > 0 && v.mode !== 'interval' && v.max_interval_s * 1000 < (v.min_interval_ms ?? 0)) out.max_interval_s = 'max_below_min';
    }
    return out;
}

/** Whether a tag of a form can be saved with the settings it has: what is not stored has none to be wrong. */
export const storageReady = (tag: Partial<TagFields>): boolean =>
    !tag.historize || Object.keys(storageErrors(storageOfTag(tag))).length === 0;

/** Fits the other settings to a mode: "every reading" has no shortest interval, that is what "one each" is for. */
export function withMode<T extends StorageDraft>(v: T, mode: StorageMode): T {
    if (mode === 'interval') return { ...v, mode, min_interval_ms: v.min_interval_ms || 60_000 };
    if (mode === 'all' || v.mode === 'interval') return { ...v, mode, min_interval_ms: 0 };
    return { ...v, mode };
}

const FIELDS = ['historize', 'mode', 'deadband', 'min_interval_ms', 'max_interval_s', 'trend_line'] as const;

/** What would be different in a tag: the settings it already has are left out. */
export function changesOf(tag: StorageValue & TagKind, d: StorageDraft): StorageDraft {
    const out: Record<string, unknown> = {};
    for (const f of FIELDS) {
        if (d[f] === undefined || d[f] === tag[f]) continue;
        if (f === 'deadband' && !hasDeadband(tag)) continue;
        if (f === 'trend_line' && !hasTrendLine(tag)) continue;
        out[f] = d[f];
    }
    return out as StorageDraft;
}

export const buildChange = (ids: number[], d: StorageDraft): StorageChange => {
    const out: Record<string, unknown> = { tag_ids: ids };
    for (const f of FIELDS) if (d[f] !== undefined) out[f] = d[f];
    return out as StorageChange;
};

export type StorageState = 'off' | 'never' | 'silent' | 'many' | 'ok';

/** Above one a second, on average, a trend of a month cannot show the difference and the disk can. */
export const MANY_PER_DAY = 90_000;

/** What there is to look at about a tag: nothing stored though it should be, or far too much. */
export function storageState(
    tag: Pick<TagStorage, 'historize' | 'readings_24h' | 'last_at' | 'mode' | 'max_interval_s'>, now: number, defaultMaxS: number,
): StorageState {
    if (!tag.historize) return 'off';
    if (tag.last_at === null) return 'never';
    if (tag.readings_24h > MANY_PER_DAY) return 'many';
    if (now - tag.last_at < TIME_UNITS.d) return 'ok';
    // Stored only when it changes, a day without a row says nothing.
    const longest = tag.max_interval_s ?? defaultMaxS;
    return tag.mode === 'change' && (longest === 0 || longest > 86_400) ? 'ok' : 'silent';
}

/** Of a reading on disk with its index, before TimescaleDB compresses it. */
export const BYTES_PER_READING = 100;

/** The space the readings of a day take, and all those that are kept; for ever is counted as a year. */
export function estimateSpace(readingsPerDay: number, retentionDays: number): { day: number; kept: number; days: number; forever: boolean } {
    const day = readingsPerDay * BYTES_PER_READING;
    const days = retentionDays > 0 ? retentionDays : 365;
    return { day, kept: day * days, days, forever: retentionDays <= 0 };
}

export function formatBytes(bytes: number, lang: string): string {
    const units = ['byte', 'kB', 'MB', 'GB', 'TB', 'PB'];
    let i = 0, n = bytes;
    while (n >= 999.5 && i < units.length - 1) { n /= 1000; i++; }
    return `${n.toLocaleString(formatLocale(lang), { maximumFractionDigits: i > 0 && n < 9.95 ? 1 : 0 })}\u00a0${units[i]}`;
}

/** The most readings a day the settings let through, when they set a limit. */
export const mostPerDay = (v: StorageValue): number | null =>
    (v.historize && v.min_interval_ms > 0 ? Math.floor(TIME_UNITS.d / v.min_interval_ms) : null);

/**
 * Whether the readings of a tag arrive so rarely that the settings store
 * every one of them, the same or not. Arriving more often, a tag stored on
 * change would have a row at least every longest interval: fewer rows than
 * that means fewer readings.
 */
export function everyOneStored(now: Pick<TagStorage, 'historize' | 'readings_24h'>, v: StorageValue, defaultMaxS: number): boolean {
    if (!now.historize || !v.historize || now.readings_24h <= 0) return false;
    const apart = 86_400 / now.readings_24h;
    if (apart < 1800 || apart * 1000 < v.min_interval_ms) return false;
    if (v.mode !== 'change') return true;
    const longest = v.max_interval_s ?? defaultMaxS;
    return longest > 0 && apart >= 2 * longest;
}
