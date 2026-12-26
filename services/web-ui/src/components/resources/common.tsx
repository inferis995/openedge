// The pieces the pages and the dialogs of Risorse e prenotazioni share.
import type { ComponentProps, ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, X } from '@/components/icons';

import type { Booking, ResourceAction, ResourceStatus } from '@/api/resources';
import { TagPicker } from '@/components/automation/common';
import { Button } from '@/components/ui/button';
import { DialogFooter } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { StatusBadge } from '@/components/ui/status-badge';
import { formatApiError } from '@/lib/api-error-handler';
import { bookingState, runState, startDelay, type BookingState } from '@/lib/resources';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

/** A field of a form, with what it means under it. */
export function FormField({ id, label, hint, className, children }: { id: string; label: string; hint?: ReactNode; className?: string; children: ReactNode }) {
    return (
        <div className={cn('grid min-w-0 grid-cols-[minmax(0,1fr)] content-start gap-1', className)}>
            <Label htmlFor={id} className="leading-5">{label}</Label>
            {children}
            {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
        </div>
    );
}

/** A number that may have decimals, typed as text and read by typedNumber. A phone's digits have no minus: signed keeps its letters. */
export function NumberInput({ signed, ...props }: ComponentProps<typeof Input> & { signed?: boolean }) {
    return <Input type="text" inputMode={signed ? 'text' : 'decimal'} autoComplete="off" {...props} />;
}

/** A tag picked, or none. */
export function TagField({ label, value, onChange, hint, className }: {
    label: string; value: number | null; onChange: (id: number | null) => void; hint?: string; className?: string;
}) {
    const { t } = useTranslation();
    return (
        <div role="group" aria-label={label} className={cn('grid min-w-0 content-start gap-1', className)}>
            <span className="text-sm font-medium leading-5">{label}</span>
            <div className="flex min-w-0 gap-1">
                <div className="min-w-0 flex-1"><TagPicker value={value ?? undefined} onChange={onChange} placeholder={t('res.form.no_tag')} /></div>
                {value !== null && (
                    <Button type="button" variant="ghost" size="icon" aria-label={t('res.form.clear_tag', { label })} onClick={() => onChange(null)}><X className="size-4" aria-hidden /></Button>
                )}
            </div>
            {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
        </div>
    );
}

/** What the server refused, said in the dialog: what was typed stays, to be corrected. */
export function Refusal({ error }: { error: unknown }) {
    const { t } = useTranslation();
    if (!error) return null;
    return (
        <p role="alert" className="flex items-start gap-2 rounded-md border border-status-warning/50 bg-status-warning/10 px-3 py-2 text-sm">
            <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden />
            <span className="min-w-0 break-words">{t('res.refused')}<br /><span className="text-muted-foreground">{formatApiError(error).message}</span></span>
        </p>
    );
}

/** Cancel and Save of a form; what still stops it from being saved is said next to them. */
export function FormFooter({ form, problem, pending, onClose, label }: { form: string; problem?: string | null; pending: boolean; onClose: () => void; label?: string }) {
    const { t } = useTranslation();
    return (
        <DialogFooter className="sm:items-center">
            {problem && <p className="text-xs text-muted-foreground sm:mr-auto">{problem}</p>}
            <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
            <Button type="submit" form={form} disabled={!!problem || pending}>{label ?? t('common.save')}</Button>
        </DialogFooter>
    );
}

/** Whether a resource is on now, since when and, when it is not as it should be, what is happening. */
export function RunBadges({ r, last, since }: { r: ResourceStatus; last?: ResourceAction; since?: string }) {
    const { t } = useTranslation();
    const run = runState(r, last);
    if (run === 'uncommanded' || run === 'suspended') return <StatusBadge tone="neutral" dot={false}>{t(`res.run.${run}`)}</StatusBadge>;
    return (
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <StatusBadge tone={r.state === 'on' ? 'good' : 'neutral'}>{t(`res.state.${r.state || 'never'}`)}</StatusBadge>
            {since && <span className="text-xs text-muted-foreground">{since}</span>}
            {run === 'waiting' && <StatusBadge tone="info" pulse>{t(`res.run.waiting_${r.desired}`)}</StatusBadge>}
            {run === 'failed' && <StatusBadge tone="critical" pulse>{t(`res.run.failed_${r.desired}`)}</StatusBadge>}
        </span>
    );
}

const BOOKING_TONE: Record<BookingState, StatusTone> = { planned: 'info', late: 'warning', under_way: 'good', finished: 'neutral', cancelled: 'neutral' };

/** Where a booking stands, in a word. */
export function BookingBadge({ b, now }: { b: Booking; now: number }) {
    const { t } = useTranslation();
    const state = bookingState(b, now);
    return <StatusBadge tone={BOOKING_TONE[state]} dot={state !== 'cancelled'}>{t(`res.bk.state.${state}`, { min: startDelay(b) })}</StatusBadge>;
}
