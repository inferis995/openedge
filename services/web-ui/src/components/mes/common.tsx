// Pieces the MES pages share: the machine and tag pickers, the order state
// badge, a figure tile.
import type { ReactNode } from 'react';
import { NativeSelect } from '@/components/ui/native-select';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import type { OrderStatus } from '@/api/mes';
import type { WaitingEntry } from '@/hooks/useQuantityEntry';
import { tagsApi } from '@/api/tags';
import { RangeBar } from '@/components/ui/range-bar';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { KpiTile } from '@/components/verticals/kit';
import type { StatusTone } from '@/lib/status';
import { Label } from '@/components/ui/label';
import { useMachines } from '@/lib/mesFormat';

export function MachineSelect({ value, onChange, allowAll, id }: { value: number | ''; onChange: (v: number | '') => void; allowAll?: boolean; id?: string }) {
    const { t } = useTranslation();
    const { data: machines = [] } = useMachines();
    return (
        <NativeSelect className="w-full" id={id} value={value} onChange={(e) => onChange(e.target.value === '' ? '' : Number(e.target.value))}>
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
};

export function StatusBadge({ status }: { status: OrderStatus }) {
    const { t } = useTranslation();
    return <ToneBadge tone={statusTone[status]} pulse={status === 'running'}>{t(`mes.status.${status}`)}</ToneBadge>;
}

const figureTone = { good: 'good', bad: 'critical', warn: 'warning' } as const;

/** A figure tile: the KPI tile of the vertical pages, with the MES tones. */
export function Figure({ label, value, unit, tone, help, period, size }: {
    label: string; value: string; unit?: string; tone?: 'good' | 'bad' | 'warn'; help?: ReactNode; period?: ReactNode; size?: 'md' | 'lg';
}) {
    return <KpiTile label={label} value={value} unit={unit} tone={tone ? figureTone[tone] : undefined} help={help} period={period} size={size} />;
}

/** Says that a quantity sent by hand has no answer yet, while it is sent again (useQuantityEntry). */
export function Unanswered({ entry }: { entry?: WaitingEntry }) {
    const { t } = useTranslation();
    if (!entry || (!entry.isPaused && entry.failureCount === 0)) return null;
    return <p role="status" className="rounded-md border border-status-warning/50 bg-status-warning/10 px-3 py-2 text-sm">{t('mes.orders.quantity_unanswered')}</p>;
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
    return <div className="grid gap-1"><Label>{label}</Label>{children}</div>;
}

export function Progress({ value }: { value: number }) {
    return (
        <RangeBar value={value} />
    );
}
