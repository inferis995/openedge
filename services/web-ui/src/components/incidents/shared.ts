// What the pieces of an incident share: the page's language for the texts the
// server sends in both, and the times on the organization's clock.
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import type { Incident, IncidentStatus, Severity } from '@/api/incidents';
import type { PriorityLevel } from '@/components/ui/priority-mark';

export const STATUSES: IncidentStatus[] = ['open', 'investigating', 'contained', 'recovered', 'closed', 'dismissed'];
export const SEVERITIES: Severity[] = ['low', 'medium', 'high', 'critical'];
export const SEVERITY_LEVEL: Record<Severity, PriorityLevel> = { critical: 1, high: 2, medium: 3, low: 4 };

export const isOpen = (x: Pick<Incident, 'status'>) => x.status !== 'closed' && x.status !== 'dismissed';

export function useLang(): 'it' | 'en' {
    const { i18n } = useTranslation();
    return i18n.language.startsWith('en') ? 'en' : 'it';
}

/** Dates on the organization's clock: "26 dic 2026, 14:37", the long form of a deadline, the day alone, the hour alone. */
export function useTimes(tz?: string) {
    const { i18n } = useTranslation();
    return useMemo(() => {
        const make = (o: Intl.DateTimeFormatOptions) => {
            const f = new Intl.DateTimeFormat(i18n.language, { ...o, timeZone: tz || undefined });
            return (iso: string) => f.format(new Date(iso));
        };
        return {
            short: make({ dateStyle: 'medium', timeStyle: 'short' }),
            full: make({ dateStyle: 'full', timeStyle: 'short' }),
            day: make({ weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' }),
            hour: make({ hour: '2-digit', minute: '2-digit' }),
        };
    }, [i18n.language, tz]);
}
