// Pieces the NIS2 incident pages share: the clock that makes the
// countdowns tick, the deadline badge, the status and severity badges, the
// strip of the reporting stages.
import { useTranslation } from 'react-i18next';
import { Clock } from 'lucide-react';
import type { Deadline, IncidentStatus, Severity } from '@/api/incidents';
import { StatusBadge } from '@/components/ui/status-badge';
import { deadlineTone, formatCountdown, liveState, remainingSeconds } from '@/lib/incidents';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

/** A deadline as a badge: the stage, the time left (or past), its tone. */
export function DeadlineBadge({ d, now, withStage = true, className }: { d: Deadline; now: number; withStage?: boolean; className?: string }) {
    const { t, i18n } = useTranslation();
    const state = liveState(d, now);
    const tone = deadlineTone({ ...d, state }, now);
    const rem = remainingSeconds(d.due_at, now);
    let label: string;
    if (state === 'met' || state === 'late') label = t(`nis2.state.${state}`);
    else if (rem !== null && (state === 'pending' || state === 'overdue' || state === 'condition')) {
        label = rem < 0 ? t('nis2.overdue_by', { time: formatCountdown(-rem, i18n.language) }) : formatCountdown(rem, i18n.language);
    } else label = t(`nis2.state.${state}`);
    return (
        <StatusBadge tone={tone} pulse={state === 'overdue'} className={className}>
            <Clock className="size-3" aria-hidden />
            {withStage && <span>{t(`nis2.stage_short.${d.stage}`)}</span>}
            <span className="tabular-nums">{label}</span>
        </StatusBadge>
    );
}

const STATUS_TONE: Record<IncidentStatus, StatusTone> = {
    open: 'critical', investigating: 'warning', contained: 'info', recovered: 'good', closed: 'neutral', dismissed: 'neutral',
};

export function IncidentStatusBadge({ status }: { status: IncidentStatus }) {
    const { t } = useTranslation();
    return <StatusBadge tone={STATUS_TONE[status]}>{t(`nis2.status.${status}`)}</StatusBadge>;
}

const SEV_TONE: Record<Severity, StatusTone> = { low: 'info', medium: 'warning', high: 'critical', critical: 'critical' };

export function SeverityBadge({ severity }: { severity: Severity }) {
    const { t } = useTranslation();
    return <StatusBadge tone={SEV_TONE[severity]} dot={severity !== 'low'}>{t(`nis2.severity.${severity}`)}</StatusBadge>;
}

export function SignificanceBadge({ significant }: { significant: boolean | null }) {
    const { t } = useTranslation();
    if (significant === null) return <StatusBadge tone="warning">{t('nis2.sig.undecided')}</StatusBadge>;
    return significant ? <StatusBadge tone="critical">{t('nis2.sig.significant')}</StatusBadge>
        : <StatusBadge tone="neutral">{t('nis2.sig.not_significant')}</StatusBadge>;
}

/** The reporting stages in a row: each with its date and state. */
export function DeadlineStrip({ deadlines, now, tz, active, onPick }: {
    deadlines: Deadline[]; now: number; tz?: string; active?: string | null; onPick?: (stage: Deadline['stage']) => void;
}) {
    const { t, i18n } = useTranslation();
    if (deadlines.length === 0) return <p className="text-sm text-muted-foreground">{t('nis2.no_deadlines')}</p>;
    const fmt = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'short', timeStyle: 'short', timeZone: tz || undefined });
    return (
        <ol className="grid gap-2 sm:grid-cols-2 lg:grid-cols-5" aria-label={t('nis2.deadlines')}>
            {deadlines.map((d) => {
                const state = liveState(d, now);
                return (
                    <li key={d.stage}>
                        <button type="button" disabled={!onPick} onClick={() => onPick?.(d.stage)}
                            className={cn('w-full rounded-md border p-3 text-left text-sm transition-colors enabled:hover:bg-muted/60',
                                active === d.stage && 'border-primary ring-1 ring-primary')}>
                            <div className="flex items-start justify-between gap-2">
                                <span className="font-medium">{t(`nis2.stage.${d.stage}`)}</span>
                                {!d.required && <span className="text-xs text-muted-foreground">{t('nis2.if_needed')}</span>}
                            </div>
                            <div className="mt-1 text-xs text-muted-foreground">
                                {d.due_at ? `${fmt.format(new Date(d.due_at))}${d.provisional ? ` (${t('nis2.estimate')})` : ''}` : t(`nis2.basis_waiting.${d.stage}`, { defaultValue: '—' })}
                            </div>
                            <div className="mt-2"><DeadlineBadge d={{ ...d, state }} now={now} withStage={false} /></div>
                            {d.submitted_at && <div className="mt-1 text-xs text-muted-foreground">{t('nis2.sent_at', { time: fmt.format(new Date(d.submitted_at)) })}</div>}
                        </button>
                    </li>
                );
            })}
        </ol>
    );
}
