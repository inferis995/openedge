import type { TFunction } from 'i18next';
import { parseEmails, type Aggregate, type ArchiveEntry, type Definition, type PeriodSpec, type ReportFormat, type Section } from '@/api/reports';
import type { StatusTone } from '@/lib/status';
import { useAuthStore } from '@/stores/useAuthStore';
import type { TagWithHierarchy } from '@/types/trend';

export const AGGREGATES: Aggregate[] = ['avg', 'min', 'max', 'last', 'sum', 'count', 'delta', 'integral'];

/** Tag name as reports show it. */
export const tagLabel = (tags: TagWithHierarchy[], id: number) => {
    const t = tags.find((x) => x.id === id);
    return t ? (t.alias || t.code) : `#${id}`;
};

const CRON_RANGE = [[0, 59], [0, 23], [1, 31], [1, 12], [0, 7]];

/** Whether the server can read a cron expression: five fields of values, ranges, lists and steps, or a word such as @daily. */
export function readableCron(cron: string): boolean {
    const fields = cron.trim().split(/\s+/);
    if (fields.length === 1) return /^@\w+$/.test(fields[0]);
    return fields.length === 5 && fields.every((f, i) => f.split(',').every((part) => {
        const m = /^(?:[*?]|(\d+)(?:-(\d+))?)(?:\/0*[1-9]\d*)?$/.exec(part);
        if (!m) return false;
        if (m[1] === undefined) return true;
        const from = Number(m[1]), to = Number(m[2] ?? m[1]);
        return CRON_RANGE[i][0] <= from && from <= to && to <= CRON_RANGE[i][1];
    }));
}

/** Whether a time zone has a name that is known; empty is the default one. */
export function knownZone(name: string): boolean {
    const zone = name.trim();
    if (/^[+-]/.test(zone)) return false;
    try {
        return zone === '' || !!new Intl.DateTimeFormat('en', { timeZone: zone });
    } catch {
        return false;
    }
}

/** The first address of a list that is not one. */
export const wrongEmail = (text: string) => parseEmails(text).find((e) => !/^[^\s@<>"]+@[^\s@<>"]+$/.test(e));

/** A date (YYYY-MM-DD) `n` days after another; as it is when it is not one. */
export function dayAfter(day: string, n: number): string {
    const at = /^\d{4}-\d{2}-\d{2}$/.test(day) ? Date.parse(`${day}T00:00:00Z`) : NaN;
    return Number.isNaN(at) ? day : new Date(at + n * 86_400_000).toISOString().slice(0, 10);
}

const MAX_PERIOD_DAYS = 400;

/** What is wrong with two chosen dates. The end of a period is the day after its last one. */
export function periodProblem(p: PeriodSpec): 'from' | 'to' | 'order' | 'long' | undefined {
    if (p.kind !== 'custom') return undefined;
    if (!p.from) return 'from';
    if (!p.to) return 'to';
    const days = (Date.parse(p.to) - Date.parse(p.from)) / 86_400_000;
    return days <= 0 ? 'order' : days > MAX_PERIOD_DAYS ? 'long' : undefined;
}

/**
 * A cron expression in words ("Every Monday at 07:00"), for the shapes people
 * use; null for the others, which are shown as they are written.
 */
export function describeCron(cron: string, t: TFunction, lang: string): string | null {
    if (!readableCron(cron)) return null;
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

export type SectionProblem = 'tags' | 'tiles' | 'tile_tags' | 'text' | 'calendar';

/** What a section still needs before the server takes it. */
function sectionProblem(s: Section, hasCalendar: boolean): SectionProblem | undefined {
    switch (s.type) {
        case 'table':
        case 'chart':
            if (!s.tags?.length) return 'tags';
            return s.by_band && s.type === 'table' && !hasCalendar ? 'calendar' : undefined;
        case 'kpi':
            if (!s.tiles?.length) return 'tiles';
            if (s.tiles.some((x) => !x.tag_id)) return 'tile_tags';
            return s.tiles.some((x) => x.band) && !hasCalendar ? 'calendar' : undefined;
        case 'text':
            return s.text?.trim() ? undefined : 'text';
        default:
            return undefined;
    }
}

export interface TemplateProblems {
    name: boolean;
    title: boolean;
    /** The report has nothing in it. */
    empty: boolean;
    /** One for each section, in their order. */
    sections: (SectionProblem | undefined)[];
}

/** What is missing in a template: the same the server refuses, said where it is to be filled in. */
export const templateProblems = (name: string, d: Definition): TemplateProblems => ({
    name: name.trim() === '',
    title: d.title.trim() === '',
    empty: d.sections.length === 0,
    sections: d.sections.map((s) => sectionProblem(s, !!d.calendar)),
});

/** Whether a template can be made into a document: its name is only for the list. */
export const canPrint = (p: TemplateProblems) => !p.title && !p.empty && p.sections.every((s) => !s);

/** Date and time without the seconds. */
export const dateTime = (iso: string, lang: string) => new Date(iso).toLocaleString(lang, { dateStyle: 'medium', timeStyle: 'short' });

/** Who may write templates and schedules: the administrators, and who was given it. */
export function useCanManageReports(): boolean {
    const { isAdmin, user } = useAuthStore();
    return isAdmin() || user?.permissions?.can_manage_reports === true;
}
