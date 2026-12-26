import type { TFunction } from 'i18next';
import type { Aggregate, ArchiveEntry, ReportFormat } from '@/api/reports';
import type { StatusTone } from '@/lib/status';
import { useAuthStore } from '@/stores/useAuthStore';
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
export function periodText(a: Pick<ArchiveEntry, 'period_from' | 'period_to' | 'timezone'> & { period_kind?: string }, lang: string): string {
    const from = new Date(a.period_from);
    const to = new Date(a.period_to);
    try {
        const zone = { timeZone: a.timezone || undefined };
        const clock = new Intl.DateTimeFormat('en-GB', { ...zone, hour: '2-digit', minute: '2-digit' });
        const wholeDays = clock.format(from) === '00:00' && clock.format(to) === '00:00' && to > from;
        if (wholeDays && a.period_kind === 'month') {
            const month = new Intl.DateTimeFormat(lang, { ...zone, month: 'long', year: 'numeric' }).format(from);
            return month.charAt(0).toUpperCase() + month.slice(1);
        }
        const fmt = new Intl.DateTimeFormat(lang, { ...zone, dateStyle: 'medium', ...(wholeDays ? {} : { timeStyle: 'short' }) });
        const first = fmt.format(from);
        const last = fmt.format(wholeDays ? new Date(to.getTime() - 1) : to);
        return first === last ? first : `${first} – ${last}`;
    } catch {
        return `${from.toLocaleString(lang)} – ${to.toLocaleString(lang)}`;
    }
}

export const humanSize = (n: number, lang: string) => {
    const mb = n >= 1 << 20;
    const v = mb ? n / (1 << 20) : Math.max(1, Math.round(n / 1024));
    return `${v.toLocaleString(lang, { maximumFractionDigits: mb ? 1 : 0 })} ${mb ? 'MB' : 'KB'}`;
};

export const FORMAT_LABEL: Record<ReportFormat, string> = { pdf: 'PDF', xlsx: 'Excel' };

/** What a section is called; the shipped examples also use types the editor does not offer. */
export const sectionName = (type: string, t: TFunction) => t(`scheduledReports.section.${type}`, { defaultValue: type.replace(/_/g, ' ') });

/** The contents of a report in words: "KPI, Tabella, Allarmi". */
export const contentsText = (sections: { type: string }[], t: TFunction) =>
    [...new Set(sections.map((s) => sectionName(s.type, t)))].join(', ');

/** Date and time without the seconds. */
export const dateTime = (iso: string, lang: string) => new Date(iso).toLocaleString(lang, { dateStyle: 'medium', timeStyle: 'short' });

/** Who may write templates and schedules: the administrators, and who was given it. */
export function useCanManageReports(): boolean {
    const { isAdmin, user } = useAuthStore();
    return isAdmin() || user?.permissions?.can_manage_reports === true;
}
