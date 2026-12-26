import { useMemo, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Segmented, Toolbar } from '@/components/ui/filters';
import { energyApi, monthPeriod, type Period } from '@/api/energy';
import type { Site, Tag } from '@/types';
import { cn } from '@/lib/utils';
import { fmt } from '@/lib/energyFormat';
import { addDays } from './period';

/** A figure and its unit, the unit lighter: the cell of every table here. */
export function Qty({ value, unit, decimals = 1, lang, strong }: {
    value: number | null | undefined; unit?: string; decimals?: number; lang: string; strong?: boolean;
}) {
    if (value === null || value === undefined || !Number.isFinite(value)) return <span className="text-muted-foreground">–</span>;
    return (
        <span className="whitespace-nowrap">
            <span className={cn(strong && 'font-semibold')}>{fmt(value, decimals, lang)}</span>
            {unit && <span className="text-muted-foreground"> {unit}</span>}
        </span>
    );
}

/** The bands of a tariff from the dearest to the cheapest: one colour, lighter and lighter. */
const BAND_TINTS = ['bg-chart-1', 'bg-chart-1/60', 'bg-chart-1/30'];
export const bandTint = (i: number) => BAND_TINTS[Math.min(i, BAND_TINTS.length - 1)];

/** The unit each carrier is metered in, from the API that converts it. */
export function useCarrierUnits(): Record<string, string> {
    const { data } = useQuery({ queryKey: ['energy-meta'], queryFn: energyApi.meta, staleTime: Infinity });
    return useMemo(() => Object.fromEntries((data?.carriers ?? []).map((c) => [c.key, c.unit])), [data]);
}

/** The tags of a select: by name, with the code only where two have the same one. */
export function TagOptions({ tags }: { tags: Tag[] }) {
    const seen = new Map<string, number>();
    const name = (x: Tag) => x.alias || x.code;
    for (const x of tags) seen.set(name(x), (seen.get(name(x)) ?? 0) + 1);
    return <>{tags.map((x) => <option key={x.id} value={x.id}>{name(x)}{(seen.get(name(x)) ?? 0) > 1 ? ` (${x.code})` : ''}</option>)}</>;
}

type Span = 'this' | 'last' | 'other';

/** The period and the site of a page: this month, last month or any days. */
export function PeriodPicker({ period, onPeriod, sites, siteId, onSite }: {
    period: Period;
    onPeriod: (p: Period) => void;
    sites?: Site[];
    siteId?: number;
    onSite?: (id: number) => void;
}) {
    const { t } = useTranslation();
    const [days, setDays] = useState(false);
    const same = (p: Period) => p.from === period.from && p.to === period.to;
    const span: Span = days ? 'other' : same(monthPeriod(new Date())) ? 'this' : same(monthPeriod(new Date(), -1)) ? 'last' : 'other';
    const pick = (s: Span) => {
        setDays(s === 'other');
        if (s !== 'other') onPeriod(monthPeriod(new Date(), s === 'last' ? -1 : 0));
    };
    // People give the last day, the API wants the one after.
    const last = addDays(period.to, -1);
    return (
        <Toolbar>
            <Segmented value={span} onValueChange={pick} label={t('vx.period')} className="max-sm:w-full" options={[
                { value: 'this', label: t('energy.this_month') },
                { value: 'last', label: t('energy.last_month') },
                { value: 'other', label: t('energy.other_days') },
            ]} />
            {span === 'other' && (
                <div className="flex items-center gap-2 text-sm text-muted-foreground max-sm:w-full">
                    <span className="max-sm:sr-only">{t('energy.from')}</span>
                    <Input type="date" className="w-40 max-sm:min-w-0 max-sm:flex-1" aria-label={t('energy.from')} value={period.from}
                        onChange={(e) => e.target.value && onPeriod({ from: e.target.value, to: e.target.value > last ? addDays(e.target.value, 1) : period.to })} />
                    <span>{t('energy.to_day')}</span>
                    <Input type="date" className="w-40 max-sm:min-w-0 max-sm:flex-1" aria-label={t('energy.last_day')} value={last} min={period.from}
                        onChange={(e) => e.target.value && onPeriod({ from: e.target.value < period.from ? e.target.value : period.from, to: addDays(e.target.value, 1) })} />
                </div>
            )}
            {sites && onSite && sites.length > 1 && (
                <NativeSelect className="max-sm:w-full" aria-label={t('energy.site')} value={siteId ?? 0} onChange={(e) => onSite(Number(e.target.value))}>
                    <option value={0}>{t('energy.all_sites')}</option>
                    {sites.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                </NativeSelect>
            )}
        </Toolbar>
    );
}

/** A group of fields of a dialog under its heading, two by two where there is room. */
export function FieldGroup({ title, children }: { title?: ReactNode; children: ReactNode }) {
    return (
        <fieldset className="grid min-w-0 gap-x-4 gap-y-3 sm:grid-cols-2 [&:not(:first-of-type)]:border-t [&:not(:first-of-type)]:pt-4">
            {title && <legend className="float-left mb-1 text-sm font-semibold sm:col-span-2">{title}</legend>}
            {children}
        </fieldset>
    );
}

/** "" or not a number is no value. */
export const numOrNull = (s: string): number | null => (s.trim() === '' || Number.isNaN(Number(s)) ? null : Number(s));

export const CARRIERS = ['electricity', 'natural_gas', 'water', 'heat', 'compressed_air', 'steam'] as const;
