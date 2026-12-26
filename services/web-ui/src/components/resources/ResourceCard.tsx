// One resource: whether it is on and should be, why, what comes next, the
// override by hand and, opened, its plan.
import { useState, type ReactNode } from 'react';
import { useMutation } from '@tanstack/react-query';
import { isSameDay } from 'date-fns';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, ChevronDown } from '@/components/icons';

import { resourcesApi, type Booking, type ResourceAction, type ResourceStatus } from '@/api/resources';
import { useNote } from '@/components/automation/useNote';
import { useCan } from '@/components/batch/useCan';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { InfoTip } from '@/components/verticals/kit';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { StatusBadge } from '@/components/ui/status-badge';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { atText, bookingLabel, bookingsOf, isForced, runState, spanText, whyNow } from '@/lib/resources';
import { cn } from '@/lib/utils';
import { RunBadges } from './common';
import { OverrideDialog } from './OverrideDialog';
import { ResourcePlan } from './ResourcePlan';
import { useReread } from './useResources';

function Fact({ label, children }: { label: string; children: ReactNode }) {
    return (
        <div className="min-w-0">
            <dt className="text-xs text-muted-foreground">{label}</dt>
            <dd className="mt-0.5 break-words text-sm">{children}</dd>
        </div>
    );
}

export function ResourceCard({ r, last, bookings, now, open, onToggle, onEdit, onDelete }: {
    r: ResourceStatus;
    /** Its last command. */
    last?: ResourceAction;
    /** The bookings around now, by id. */
    bookings: Map<number, Booking>;
    now: number;
    open: boolean;
    onToggle: () => void;
    /** Given to the administrators only. */
    onEdit?: () => void;
    onDelete?: () => void;
}) {
    const { t, i18n } = useTranslation();
    const reread = useReread();
    const note = useNote();
    const mayForce = useCan('can_write_tags');
    const [forcing, setForcing] = useState(false);
    const lang = i18n.language;
    const today = new Date(now);
    // "Fino alle 9" but "fino al 25 dic, 09:00": the words before a time follow it.
    const at = (v: string) => ({ at: atText(v, lang, today), context: isSameDay(new Date(v), today) ? undefined : 'date' });
    const auto = useMutation({
        mutationFn: () => resourcesApi.setMode(r.id, 'auto'),
        onSuccess: () => { reread(); showApiSuccess(t('res.mode.done.auto', { code: r.code })); },
        onError: (e) => showApiError(e),
    });
    const forced = isForced(r, now);
    const run = runState(r, last);
    const commanded = run !== 'uncommanded' && run !== 'suspended';
    const why = whyNow(r, bookings, now);
    const b = why.booking;
    const because = why.kind === 'manual' ? (r.mode_until ? t('res.why.manual_until', { by: r.mode_by, ...at(r.mode_until) }) : t('res.why.manual', { by: r.mode_by }))
        : b ? t(`res.why.${why.kind}`, { what: bookingLabel(b), ...at(why.kind === 'before' ? b.from : b.to) })
            : r.window ? t('res.why.unnamed', at(r.window.end)) : t('res.why.none');
    const nextUp = r.next && bookingsOf(r.next, bookings).map(bookingLabel).join(', ');
    const can: RowAction[] = [
        ...(mayForce && forced ? [{ id: 'auto', label: t('res.mode.auto_now'), onSelect: () => auto.mutate(), disabled: auto.isPending, primary: true }] : []),
        ...(mayForce && commanded ? [{ id: 'force', label: t('res.mode.button'), onSelect: () => setForcing(true), primary: true }] : []),
        ...(onEdit ? [{ id: 'edit', label: t('common.edit'), onSelect: onEdit }] : []),
        ...(onDelete ? [{ id: 'delete', label: t('common.delete'), onSelect: onDelete, destructive: true, separatorBefore: true }] : []),
    ];
    const subtitle = [r.name, r.kind].filter(Boolean).join(', ');
    return (
        <Card className="p-4">
            <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
                <div className="min-w-0 flex-1 basis-40">
                    <h2 className="break-words text-base font-semibold leading-6">{r.code}</h2>
                    {subtitle && <p className="break-words text-sm text-muted-foreground">{subtitle}</p>}
                </div>
                {can.length > 0 && <RowActions label={r.code} actions={can} />}
            </div>
            <dl className="mt-3 grid grid-cols-2 gap-x-4 gap-y-3 lg:grid-cols-[minmax(0,1.2fr)_minmax(0,0.8fr)_minmax(0,2fr)_minmax(0,1.6fr)]">
                <Fact label={t('res.now')}>
                    <span className="flex flex-wrap items-center gap-x-1">
                        <RunBadges r={r} last={last} since={r.state_changed_at ? t('res.state.since', at(r.state_changed_at)) : undefined} />
                        {!commanded && <InfoTip className="-my-1">{t(`res.run.${run}_help`)}</InfoTip>}
                    </span>
                </Fact>
                <Fact label={t('res.should')}>{t(`res.state.${r.desired}`)}</Fact>
                <Fact label={t('res.why_label')}>
                    {why.kind === 'manual' ? <StatusBadge tone="warning" className="h-auto max-w-full whitespace-normal rounded-md [overflow-wrap:anywhere]">{because}</StatusBadge> : because}
                </Fact>
                <Fact label={t('res.next_label')}>
                    {r.next ? <><span>{spanText(r.next.start, r.next.end, lang, today)}</span>{nextUp && <span className="block text-xs text-muted-foreground">{nextUp}</span>}</>
                        : <span className="text-muted-foreground">{t('res.next_none')}</span>}
                </Fact>
            </dl>
            {run === 'failed' && last && (
                <Alert variant="destructive" className="mt-3"><AlertTriangle aria-hidden />
                    <AlertDescription className="break-words">{t('res.failure', { ...at(last.at), detail: note(last.detail) })} ({t('res.attempts', { count: last.attempts })})</AlertDescription>
                </Alert>
            )}
            <Button variant="ghost" size="sm" className="-mb-2 -ml-2 mt-2 gap-1 px-2 text-muted-foreground" aria-expanded={open} onClick={onToggle}>
                <ChevronDown className={cn('size-4 transition-transform', open && 'rotate-180')} aria-hidden />
                {t(open ? 'res.hide_plan' : 'res.show_plan')}<span className="sr-only"> {r.code}</span>
            </Button>
            {open && <div className="mt-3 border-t pt-3"><ResourcePlan resource={r} /></div>}
            {forcing && <OverrideDialog resource={r} onClose={() => setForcing(false)} />}
        </Card>
    );
}
