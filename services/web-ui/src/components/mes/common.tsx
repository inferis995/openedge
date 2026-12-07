// Pieces the MES pages share: the machine and tag pickers, the order state
// badge, a figure tile.
import type { ReactNode, SelectHTMLAttributes } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import type { OrderStatus } from '@/api/mes';
import { tagsApi } from '@/api/tags';
import { Badge } from '@/components/ui/badge';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';
import { selectClass, useMachines } from '@/lib/mesFormat';

export function NativeSelect({ className, children, ...props }: SelectHTMLAttributes<HTMLSelectElement> & { children: ReactNode }) {
    return <select className={cn(selectClass, className)} {...props}>{children}</select>;
}

export function MachineSelect({ value, onChange, allowAll, id }: { value: number | ''; onChange: (v: number | '') => void; allowAll?: boolean; id?: string }) {
    const { t } = useTranslation();
    const { data: machines = [] } = useMachines();
    return (
        <NativeSelect id={id} value={value} onChange={(e) => onChange(e.target.value === '' ? '' : Number(e.target.value))}>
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
        <NativeSelect id={id} value={value} onChange={(e) => onChange(e.target.value === '' ? '' : Number(e.target.value))}>
            <option value="">{t('mes.no_tag')}</option>
            {tags.map((tg) => (
                <option key={tg.id} value={tg.id}>{tg.alias ?? tg.code} ({tg.gateway_name ?? '?'})</option>
            ))}
        </NativeSelect>
    );
}

const statusColor: Record<OrderStatus, string> = {
    planned: 'bg-slate-500/10 text-slate-500',
    released: 'bg-sky-500/10 text-sky-600',
    running: 'bg-green-500/15 text-green-600',
    paused: 'bg-amber-500/15 text-amber-600',
    completed: 'bg-indigo-500/10 text-indigo-600',
    closed: 'bg-zinc-500/10 text-zinc-500',
};

export function StatusBadge({ status }: { status: OrderStatus }) {
    const { t } = useTranslation();
    return <Badge className={cn('border-none', statusColor[status])}>{t(`mes.status.${status}`)}</Badge>;
}

export function Figure({ label, value, unit, tone }: { label: string; value: string; unit?: string; tone?: 'good' | 'bad' | 'warn' }) {
    return (
        <div className="rounded-lg border bg-card p-3">
            <div className="text-xs text-muted-foreground">{label}</div>
            <div className={cn('text-2xl font-semibold tabular-nums',
                tone === 'good' && 'text-green-600', tone === 'bad' && 'text-red-600', tone === 'warn' && 'text-amber-600')}>
                {value}{unit && <span className="ml-1 text-sm font-normal text-muted-foreground">{unit}</span>}
            </div>
        </div>
    );
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
    return <div className="grid gap-1"><Label>{label}</Label>{children}</div>;
}

export function Progress({ value }: { value: number }) {
    return (
        <div className="h-2 w-full rounded bg-muted">
            <div className="h-2 rounded bg-primary" style={{ width: `${Math.min(100, Math.max(0, value))}%` }} />
        </div>
    );
}
