// The pieces the pages and the dialogs of Risorse e prenotazioni share.
import type { ComponentProps, ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, X } from '@/components/icons';

import type { Booking, ResourceAction, ResourceStatus } from '@/api/resources';
import { TagPicker } from '@/components/automation/common';
import { useNote } from '@/components/automation/useNote';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DialogFooter } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { StatusBadge } from '@/components/ui/status-badge';
import { formatApiError } from '@/lib/api-error-handler';
import { bookingState, runState, startDelay, type BookingState } from '@/lib/resources';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

/** A field of a form, with what it means under it. */
export function FormField({ id, label, hint, className, children }: { id: string; label: string; hint?: ReactNode; className?: string; children: ReactNode }) {
    return <Field htmlFor={id} label={label} hint={hint} className={cn('min-w-0', className)}>{children}</Field>;
}

/** A part of a long form, with a line above it. */
export function FormPart({ className, children }: { className?: string; children: ReactNode }) {
    return <div className="min-w-0 border-t pt-4"><fieldset className={cn('grid gap-3', className)}>{children}</fieldset></div>;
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
        <div role="group" aria-label={label} className={cn('min-w-0', className)}><Field label={label} hint={hint}>
            <div className="flex min-w-0 gap-1">
                <div className="min-w-0 flex-1"><TagPicker value={value ?? undefined} onChange={onChange} placeholder={t('res.form.no_tag')} /></div>
                {value !== null && (
                    <IconButton icon={X} label={t('res.form.clear_tag', { label })} onClick={() => onChange(null)} />
                )}
            </div>
        </Field></div>
    );
}

/** What the server refused, said in the dialog: what was typed stays, to be corrected. */
export function Refusal({ error }: { error: unknown }) {
    const { t } = useTranslation();
    const note = useNote();
    if (!error) return null;
    const { message } = formatApiError(error);
    return (
        <Alert variant="destructive"><AlertTriangle aria-hidden />
            <AlertDescription className="break-words"><p className="font-medium">{t('res.refused')}</p><p>{note(message) || message}</p></AlertDescription>
        </Alert>
    );
}

/** Cancel and Save of a form; what still stops it from being saved is said next to them. */
export function FormFooter({ form, problem, pending, onClose, label }: { form: string; problem?: string | null; pending: boolean; onClose: () => void; label?: string }) {
    const { t } = useTranslation();
    return (
        <DialogFooter className="sm:items-center">
            {problem && <p className="text-sm text-muted-foreground sm:mr-auto">{problem}</p>}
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
