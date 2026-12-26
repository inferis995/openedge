import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { reportsApi } from '@/api/reports';

export interface CalendarOption { value: string; label: string; bands: string[] }

/** The band calendars a tariff can follow: the ready ones and the organization's own. */
export function useCalendars(): CalendarOption[] {
    const { data } = useQuery({ queryKey: ['report-calendars'], queryFn: reportsApi.calendars });
    const options: CalendarOption[] = [];
    for (const [k, p] of Object.entries(data?.presets ?? {})) options.push({ value: k, label: p.name, bands: p.calendar.bands.map((b) => b.key) });
    for (const c of data?.calendars ?? []) options.push({ value: `calendar:${c.id}`, label: c.name, bands: c.definition.bands.map((b) => b.key) });
    return options;
}

export function useLang(): 'it' | 'en' {
    return useTranslation().i18n.language?.startsWith('en') ? 'en' : 'it';
}

/** The line above a list: what it is for, and the button that adds to it. */
export function ListHead({ title, help, add, onAdd, main = true }: { title?: ReactNode; help: ReactNode; add?: string; onAdd?: () => void; main?: boolean }) {
    return (
        <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
            <div className="min-w-0 max-w-[72ch]">
                {title && <h2 className="text-base font-semibold">{title}</h2>}
                <p className="text-sm text-muted-foreground">{help}</p>
            </div>
            {add && <Button variant={main ? 'default' : 'outline'} onClick={onAdd}><Plus size={16} /> {add}</Button>}
        </div>
    );
}

/** Several of a short list, each with its tick. */
export function CheckList<T extends { id: number; name: string; note?: string }>({ items, value, onChange, label, empty }: {
    items: T[]; value: number[]; onChange: (ids: number[]) => void; label: string; empty: string;
}) {
    if (items.length === 0) return <p className="text-sm text-muted-foreground">{empty}</p>;
    return (
        <div role="group" aria-label={label} className="max-h-48 divide-y overflow-y-auto rounded-md border">
            {items.map((x) => (
                <label key={x.id} className="flex cursor-pointer items-center gap-3 px-3 py-2 text-sm hover:bg-muted/60 max-sm:min-h-11">
                    <Checkbox checked={value.includes(x.id)} onCheckedChange={() => onChange(value.includes(x.id) ? value.filter((v) => v !== x.id) : [...value, x.id])} />
                    <span className="min-w-0 flex-1 truncate">{x.name}</span>
                    {x.note && <span className="shrink-0 text-xs text-muted-foreground">{x.note}</span>}
                </label>
            ))}
        </div>
    );
}
