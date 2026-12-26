// How far a value can be trusted and why, in words: the same everywhere a
// value is shown. The codes are the server's (internal/models/quality.go);
// the words are in i18n/locales/*/quality.json.
import type { TFunction } from 'i18next';
import type { StatusTone } from '@/lib/status';

export const QUALITY_GOOD = 0;
export const QUALITY_UNCERTAIN = 1;
export const QUALITY_BAD = 2;

/** Why a value is not good, or why a good one is not the device's (manual). */
export const QUALITY_REASONS = [
    'comm_failure', 'device_error', 'sensor_failure', 'out_of_range', 'config_error', 'stale',
    'no_data', 'disabled', 'manual', 'simulated', 'input_not_good',
] as const;
export type QualityReason = typeof QUALITY_REASONS[number];

const REASON_TONES: Partial<Record<QualityReason, StatusTone>> = {
    stale: 'warning',
    no_data: 'warning',
    manual: 'warning',
    simulated: 'info',
    disabled: 'neutral',
};

const isReason = (r: string | undefined | null): r is QualityReason => (QUALITY_REASONS as readonly string[]).includes(r ?? '');

function qualityKey(q: number | undefined | null): 'good' | 'uncertain' | 'bad' | 'unknown' {
    switch (q) {
        case QUALITY_GOOD: return 'good';
        case QUALITY_UNCERTAIN: return 'uncertain';
        case QUALITY_BAD: return 'bad';
        default: return 'unknown';
    }
}

/** The tone of a StatusBadge for a value with this quality and reason. */
export function qualityTone(q: number | undefined | null, reason?: string | null): StatusTone {
    const own = isReason(reason) ? REASON_TONES[reason] : undefined;
    if (own) return own;
    switch (q) {
        case QUALITY_GOOD: return 'good';
        case QUALITY_UNCERTAIN: return 'warning';
        case QUALITY_BAD: return 'critical';
        default: return 'neutral';
    }
}

/** In a word or two: the reason when there is one, otherwise the quality. */
export function qualityLabel(t: TFunction, q: number | undefined | null, reason?: string | null): string {
    return isReason(reason) ? t(`quality.reason.${reason}`) : t(`quality.${qualityKey(q)}`);
}

/** One sentence: what it means and where to look. */
export function qualityHint(t: TFunction, q: number | undefined | null, reason?: string | null): string {
    return isReason(reason) ? t(`quality.reason_hint.${reason}`) : t(`quality.${qualityKey(q)}_hint`);
}
