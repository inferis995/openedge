import type { TFunction } from 'i18next';
import type { TagFields } from '@/types';
import { isReadOnlyAddress, takesScanRate } from '../addresses';
import { fieldText } from '../tagFields';
import { formatDuration } from './tagValue';

// What a closed section of the form holds, in a line.

export const readingSummary = (t: TFunction, f: TagFields, driver: string): string => {
    if (!f.enabled) return t('tagForm.sum.off');
    if (!takesScanRate(driver) || (driver === 'KNX_IP' && !f.scan_rate_ms)) return t('tagForm.sum.on_arrival');
    return f.scan_rate_ms ? t('tagForm.sum.every', { time: formatDuration(f.scan_rate_ms / 1000) }) : t('tagForm.sum.gateway_rate');
};

export function conversionSummary(t: TFunction, f: TagFields): string {
    if (f.data_type === 'BOOL') return t(f.invert ? 'tagForm.sum.inverted' : 'tagForm.sum.none');
    if (!f.scaling_enabled) return t('tagForm.sum.none');
    if (f.scaling_mode === 'table') return t('tagForm.sum.points', { count: f.scaling_table?.length ?? 0 });
    const ends = (from: 'scaling_raw_min' | 'scaling_eu_min', to: 'scaling_raw_max' | 'scaling_eu_max') =>
        t('tagForm.sum.range_ends', { from: fieldText(t, from, f[from]), to: fieldText(t, to, f[to], f.eu_unit) });
    return t('tagForm.sum.range', { raw: ends('scaling_raw_min', 'scaling_raw_max'), value: ends('scaling_eu_min', 'scaling_eu_max') });
}

export function displaySummary(t: TFunction, f: TagFields, numeric: boolean): string {
    const states = Object.keys(f.value_labels ?? {}).length;
    const said = [
        numeric && t('tagForm.sum.decimals', { count: f.eu_decimals }),
        states > 0 && t('tagForm.sum.states', { count: states }),
        f.description,
    ].filter(Boolean);
    return said.length ? said.join(', ') : t('tagForm.sum.plain');
}

export function historySummary(t: TFunction, f: TagFields): string {
    if (!f.historize) return t('tagForm.sum.no_history');
    return f.historize_mode === 'interval'
        ? t('tagForm.sum.history_every', { time: formatDuration((f.historize_min_interval_ms || 0) / 1000) })
        : t(`tags.choices.historize_mode.${f.historize_mode}`);
}

export function writingSummary(t: TFunction, f: TagFields, driver: string): string {
    if (f.write_access === 'none' || isReadOnlyAddress(driver, f.code)) return t('tagForm.sum.read_only');
    const who = t(`tags.choices.write_access.${f.write_access}`);
    const [min, max] = [f.write_min, f.write_max].map((v, i) => (v === null ? null : fieldText(t, i ? 'write_max' : 'write_min', v, f.eu_unit)));
    if (min !== null && max !== null) return t('tagForm.sum.from_to', { who, min, max });
    return min !== null ? t('tagForm.sum.from', { who, min }) : max !== null ? t('tagForm.sum.to', { who, max }) : who;
}
