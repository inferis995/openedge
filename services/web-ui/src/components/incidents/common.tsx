// Pieces the NIS2 incident pages share: the time left to a deadline, the
// status, the severity and the significance in words, a field with its
// explanation, the editor of a list of rows.
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Plus, Trash2 } from '@/components/icons';
import type { Deadline, IncidentStatus, Severity } from '@/api/incidents';
import { SEVERITY_LEVEL } from '@/components/incidents/shared';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { PriorityLabel } from '@/components/ui/priority-mark';
import { StatusBadge } from '@/components/ui/status-badge';
import { InfoTip } from '@/components/verticals/kit';
import { deadlineTone, formatCountdown, liveState, remainingSeconds } from '@/lib/incidents';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

/** The time left to a deadline, or how it went. Boxed only when it is close or past: a deadline a month away is just a figure. */
export function DeadlineTime({ d, now, className }: { d: Deadline; now: number; className?: string }) {
    const { t, i18n } = useTranslation();
    const state = liveState(d, now);
    const tone = deadlineTone({ ...d, state }, now);
    const rem = remainingSeconds(d.due_at, now);
    let label = t(`nis2.state.${state}`);
    if (rem !== null && (state === 'pending' || state === 'overdue' || state === 'condition')) {
        label = rem < 0 ? t('nis2.overdue_by', { time: formatCountdown(-rem, i18n.language) }) : formatCountdown(rem, i18n.language);
    }
    if (tone === 'info') return <span className={cn('whitespace-nowrap text-sm font-medium', className)}>{label}</span>;
    if (tone === 'neutral') return <span className={cn('whitespace-nowrap text-sm text-muted-foreground', className)}>{label}</span>;
    return <StatusBadge tone={tone} dot={tone === 'good'} className={className}>{label}</StatusBadge>;
}

const STATUS_TONE: Record<IncidentStatus, StatusTone> = {
    open: 'warning', investigating: 'info', contained: 'info', recovered: 'good', closed: 'neutral', dismissed: 'neutral',
};

export function IncidentStatusBadge({ status }: { status: IncidentStatus }) {
    const { t } = useTranslation();
    return <StatusBadge tone={STATUS_TONE[status]}>{t(`nis2.status.${status}`)}</StatusBadge>;
}

export function IncidentSeverity({ severity, active = true }: { severity: Severity; active?: boolean }) {
    const { t } = useTranslation();
    return <PriorityLabel level={SEVERITY_LEVEL[severity]} active={active}>{t(`nis2.severity.${severity}`)}</PriorityLabel>;
}

/** Undecided is the one that waits for a person; the other two are facts. */
export function Significance({ significant }: { significant: boolean | null }) {
    const { t } = useTranslation();
    if (significant === null) return <StatusBadge tone="warning" dot={false}>{t('nis2.sig.undecided')}</StatusBadge>;
    return <span className={cn('text-sm', significant ? 'font-medium' : 'text-muted-foreground')}>{t(significant ? 'nis2.sig.significant' : 'nis2.sig.not_significant')}</span>;
}

/** A field whose meaning takes more than a line: the explanation is behind the "i". */
export function InfoField({ id, label, help, hint, children, className }: {
    id: string; label: string; help?: string; hint?: ReactNode; children: ReactNode; className?: string;
}) {
    const { t } = useTranslation();
    return (
        <Field label={label} htmlFor={id} hint={hint} className={className} action={help ? <InfoTip label={t('nis2.about', { name: label })} className="-my-1.5 self-center">{help}</InfoTip> : undefined}>
            {children}
        </Field>
    );
}

/** One part of a long form: what it is about on the left, its fields on the right. */
export function FormPart({ title, description, children, className }: { title: string; description?: ReactNode; children: ReactNode; className?: string }) {
    return (
        <section className="grid gap-x-8 gap-y-4 p-4 sm:p-5 lg:grid-cols-[13rem_minmax(0,1fr)]">
            <div className="space-y-1">
                <h3 className="text-base font-semibold">{title}</h3>
                {description && <p className="text-sm text-muted-foreground">{description}</p>}
            </div>
            <div className={cn('grid content-start gap-4 sm:grid-cols-2', className)}>{children}</div>
        </section>
    );
}

/** A list of rows to edit in a form: add, change, delete. */
export function RowsEditor<T>({ label, help, rows, onChange, blank, render, ro, addLabel, className }: {
    label: string; help?: string; rows: T[]; onChange: (rows: T[]) => void; blank: T; ro: boolean; render: (row: T, upd: (r: T) => void) => ReactNode;
    addLabel?: string; className?: string;
}) {
    const { t } = useTranslation();
    return (
        <div role="group" aria-label={label} className={cn('space-y-2', className)}>
            <div className="flex items-center gap-1 text-sm font-medium">{label}{help && <InfoTip label={t('nis2.about', { name: label })} className="-my-1.5">{help}</InfoTip>}</div>
            {ro && rows.length === 0 && <p className="text-sm text-muted-foreground">–</p>}
            {rows.map((r, i) => (
                <div key={i} className="flex items-start gap-1 border-b pb-2 last-of-type:border-b-0 sm:border-b-0 sm:pb-0">
                    <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">{render(r, (nr) => onChange(rows.map((x, j) => (j === i ? nr : x))))}</div>
                    {!ro && <IconButton icon={Trash2} label={t('common.delete')} onClick={() => onChange(rows.filter((_, j) => j !== i))} />}
                </div>
            ))}
            {!ro && <Button type="button" variant="outline" size="sm" onClick={() => onChange([...rows, { ...blank }])}><Plus className="size-4" aria-hidden />{addLabel ?? t('common.add')}</Button>}
        </div>
    );
}
