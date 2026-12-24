import type { TFunction } from 'i18next';
import type { Aggregate, ArchiveEntry } from '@/api/reports';
import type { StatusTone } from '@/lib/status';
import type { TagWithHierarchy } from '@/types/trend';

export const AGGREGATES: Aggregate[] = ['avg', 'min', 'max', 'last', 'sum', 'count', 'delta', 'integral'];

/** Tag name as reports show it. */
export const tagLabel = (tags: TagWithHierarchy[], id: number) => {
    const t = tags.find((x) => x.id === id);
    return t ? (t.alias || t.code) : `#${id}`;
};

/**
 * A cron expression in words ("Every Monday at 07:00"), for the shapes people
 * use; null for the others, which are shown as they are written.
 */
export function describeCron(cron: string, t: TFunction, lang: string): string | null {
    const m = /^(\d{1,2})\s+(\d{1,2}|\*)\s+(\d{1,2}|\*)\s+\*\s+([0-7]|\*)$/.exec(cron.trim());
    if (!m) return null;
    const [, min, hour, dom, dow] = m;
    if (hour === '*') return min === '0' && dom === '*' && dow === '*' ? t('scheduledReports.cron.hourly') : null;
    const time = `${hour.padStart(2, '0')}:${min.padStart(2, '0')}`;
    if (dom === '*' && dow === '*') return t('scheduledReports.when.daily', { time });
    if (dom === '*') {
        // 1 January 2024 was a Monday.
        const day = new Date(2024, 0, Number(dow) || 7).toLocaleDateString(lang, { weekday: 'long' });
        return t('scheduledReports.when.weekly', { day, time });
    }
    return dow === '*' ? t('scheduledReports.when.monthly', { day: Number(dom), time }) : null;
}

const OUTCOME_TONE: Record<string, StatusTone> = { ok: 'good', queued: 'info', retrying: 'warning', failed: 'critical' };

/** A schedule's last status, "failed: why", split into what to show. */
export function outcomeOf(status: string): { key: string; tone: StatusTone; detail: string } {
    const i = status.indexOf(':');
    const key = i < 0 ? status : status.slice(0, i);
    return { key, tone: OUTCOME_TONE[key] ?? 'neutral', detail: i < 0 ? '' : status.slice(i + 1).trim() };
}

export const DELIVERY_TONE: Record<string, StatusTone> = {
    sent: 'good', archived: 'neutral', pending: 'info', retrying: 'warning', no_recipients: 'warning', not_sent: 'critical',
};

/** The days a report covers, in its own time zone: its end is midnight of the day after. */
export function periodText(a: Pick<ArchiveEntry, 'period_from' | 'period_to' | 'timezone'>, lang: string): string {
    const from = new Date(a.period_from);
    const to = new Date(a.period_to);
    try {
        const zone = { timeZone: a.timezone || undefined };
        const clock = new Intl.DateTimeFormat('en-GB', { ...zone, hour: '2-digit', minute: '2-digit' });
        const wholeDays = clock.format(from) === '00:00' && clock.format(to) === '00:00' && to > from;
        const fmt = new Intl.DateTimeFormat(lang, { ...zone, dateStyle: 'medium', ...(wholeDays ? {} : { timeStyle: 'short' }) });
        return fmt.formatRange(from, wholeDays ? new Date(to.getTime() - 1) : to);
    } catch {
        return `${from.toLocaleString(lang)} – ${to.toLocaleString(lang)}`;
    }
}

export const humanSize = (n: number, lang: string) => {
    const mb = n >= 1 << 20;
    const v = mb ? n / (1 << 20) : Math.max(1, Math.round(n / 1024));
    return `${v.toLocaleString(lang, { maximumFractionDigits: mb ? 1 : 0 })} ${mb ? 'MB' : 'KB'}`;
};
