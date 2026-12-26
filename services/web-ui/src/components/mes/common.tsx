// Pieces the MES pages share: the machine and tag pickers, the order state
// badge, a figure tile, a field that names its control.
import { Fragment, cloneElement, isValidElement, useId, type ReactElement, type ReactNode } from 'react';
import { NativeSelect } from '@/components/ui/native-select';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import type { OrderStatus } from '@/api/mes';
import type { WaitingEntry } from '@/hooks/useQuantityEntry';
import { tagsApi } from '@/api/tags';
import { Field as UiField } from '@/components/ui/field';
import { RangeBar } from '@/components/ui/range-bar';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { KpiTile } from '@/components/verticals/kit';
import type { StatusTone } from '@/lib/status';
import { useMachines } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';

export function MachineSelect({ value, onChange, allowAll, id, className, label }: {
    value: number | ''; onChange: (v: number | '') => void; allowAll?: boolean; id?: string; className?: string;
    /** Its name for a screen reader, where no label is drawn. */
    label?: string;
}) {
    const { t } = useTranslation();
    const { data: machines = [] } = useMachines();
    return (
        <NativeSelect className={cn('w-full', className)} id={id} aria-label={label} value={value} onChange={(e) => onChange(e.target.value === '' ? '' : Number(e.target.value))}>
            <option value="">{allowAll ? t('mes.all_machines') : t('mes.pick_machine')}</option>
            {machines.map((m) => (
                <option key={m.id} value={m.id}>{m.line ? `${m.line} / ${m.name}` : m.name}</option>
            ))}
        </NativeSelect>
    );
}

export function TagSelect({ value, onChange, id }: { value: number | ''; onChange: (v: number | '') => void; id?: string }) {
    const { t } = useTranslation();
    const { data: tags = [] } = useQuery({ queryKey: ['tags-with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
    return (
        <NativeSelect className="w-full" id={id} value={value} onChange={(e) => onChange(e.target.value === '' ? '' : Number(e.target.value))}>
            <option value="">{t('mes.no_tag')}</option>
            {tags.map((tg) => (
                <option key={tg.id} value={tg.id}>{tg.alias ?? tg.code} ({tg.gateway_name ?? '?'})</option>
            ))}
        </NativeSelect>
    );
}

const statusTone: Record<OrderStatus, StatusTone> = {
    planned: 'neutral',
    released: 'info',
    running: 'good',
    paused: 'warning',
    completed: 'neutral',
    closed: 'neutral',
    cancelled: 'neutral',
};

export function StatusBadge({ status }: { status: OrderStatus }) {
    const { t } = useTranslation();
    return <ToneBadge tone={statusTone[status]}>{t(`mes.status.${status}`)}</ToneBadge>;
}

const figureTone = { good: 'good', bad: 'critical', warn: 'warning' } as const;

/** A figure tile: the KPI tile of the vertical pages, with the MES tones. */
export function Figure({ label, value, unit, tone, help, period, size, className }: {
    label: string; value: string; unit?: string; tone?: 'good' | 'bad' | 'warn'; help?: ReactNode; period?: ReactNode; size?: 'md' | 'lg'; className?: string;
}) {
    return <KpiTile label={label} value={value} unit={unit} tone={tone ? figureTone[tone] : undefined} help={help} period={period} size={size} className={className} />;
}

/** Says that a quantity sent by hand has no answer yet, while it is sent again (useQuantityEntry). */
export function Unanswered({ entry }: { entry?: WaitingEntry }) {
    const { t } = useTranslation();
    if (!entry || (!entry.isPaused && entry.failureCount === 0)) return null;
    return <p role="status" className="rounded-md border border-status-warning/40 bg-status-warning/10 px-3 py-2 text-sm">{t('mes.orders.quantity_unanswered')}</p>;
}

/** A field of a form: the label names the control under it, without an id to write by hand. */
export function Field({ label, children, hint, error, optional, className }: { label: ReactNode; children: ReactNode; hint?: ReactNode; error?: ReactNode; optional?: boolean; className?: string }) {
    const auto = useId();
    const control = isValidElement(children) && children.type !== Fragment ? children as ReactElement<{ id?: string }> : null;
    const id = control?.props.id ?? auto;
    return (
        <UiField label={label} htmlFor={control ? id : undefined} hint={hint} error={error} optional={optional} className={cn('min-w-0 grid-cols-[minmax(0,1fr)]', className)}>
            {control ? cloneElement(control, { id }) : children}
        </UiField>
    );
}

/** A group of fields in a form, under its heading. */
export function FieldGroup({ title, hint, children, className }: { title: ReactNode; hint?: ReactNode; children: ReactNode; className?: string }) {
    return (
        <fieldset className="min-w-0 border-t pt-4 first:border-t-0 first:pt-0">
            <legend className="float-left mb-3 w-full text-sm font-semibold">{title}{hint && <span className="mt-0.5 block text-xs font-normal text-muted-foreground">{hint}</span>}</legend>
            <div className={cn('clear-both grid gap-4 sm:grid-cols-2', className)}>{children}</div>
        </fieldset>
    );
}

export function Progress({ value, className, label }: { value: number; className?: string; label?: string }) {
    return <RangeBar value={value} className={className} label={label} />;
}
