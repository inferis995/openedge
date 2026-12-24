import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, ArrowUpDown, Filter, X } from '@/components/icons';
import type { CustomFieldDef } from '@/api/customFields';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { TableHead } from '@/components/ui/table';
import { cn } from '@/lib/utils';
import { fieldLabel, formatValue, optionLabel } from '@/lib/customFields';
import { CustomFieldInput } from './CustomFieldInput';
import type { CustomFilter, useCustomList } from './useCustomList';
import { NativeSelect } from '@/components/ui/native-select';

type ListState = ReturnType<typeof useCustomList>;

const filterable = (d: CustomFieldDef) => d.type !== 'long_text';

/**
 * The toolbar button that narrows a list by its custom fields: pick a field,
 * then a value (a choice, a yes/no, a contained text) or bounds (numbers and
 * dates). The filters apply on the server, over every record.
 */
export function CustomFilterMenu({ list }: { list: ListState }) {
    const { t } = useTranslation();
    const fields = list.defs.filter(filterable);
    const [open, setOpen] = useState(false);
    const [key, setKey] = useState('');
    if (fields.length === 0) return null;
    const d = fields.find((f) => f.key === key) ?? fields[0];
    const get = (op: CustomFilter['op']) => list.filters.find((f) => f.key === d.key && f.op === op)?.value ?? '';
    return (
        <Popover open={open} onOpenChange={setOpen}>
            <PopoverTrigger asChild>
                <Button variant="outline" size="sm" className="gap-2">
                    <Filter className="size-4" aria-hidden /> {t('customFields.filter.button')}
                    {list.filters.length > 0 && <span className="rounded-full bg-primary px-1.5 text-xs text-primary-foreground">{list.filters.length}</span>}
                </Button>
            </PopoverTrigger>
            <PopoverContent align="end" className="w-80 space-y-3">
                <div className="grid gap-1.5">
                    <Label htmlFor="cf-filter-field">{t('customFields.filter.field')}</Label>
                    <NativeSelect id="cf-filter-field" className="w-full" value={d.key} onChange={(e) => setKey(e.target.value)}>
                        {fields.map((f) => <option key={f.key} value={f.key}>{fieldLabel(f, list.lang)}</option>)}
                    </NativeSelect>
                </div>
                <FilterEditor d={d} get={get} set={(op, v) => list.setFilter(d.key, op, v)} lang={list.lang} />
                <div className="flex justify-between gap-2 border-t pt-3">
                    <Button variant="ghost" size="sm" onClick={list.clearFilters} disabled={!list.active}>{t('customFields.filter.clear_all')}</Button>
                    <Button size="sm" onClick={() => setOpen(false)}>{t('customFields.filter.done')}</Button>
                </div>
            </PopoverContent>
        </Popover>
    );
}

function FilterEditor({ d, get, set, lang }: { d: CustomFieldDef; get: (op: CustomFilter['op']) => string; set: (op: CustomFilter['op'], v: string) => void; lang: string }) {
    const { t } = useTranslation();
    switch (d.type) {
        case 'number':
        case 'integer':
        case 'date':
        case 'datetime': {
            const kind = d.type === 'number' || d.type === 'integer' ? 'text' : 'date';
            return (
                <div className="grid grid-cols-2 gap-2">
                    <div className="grid gap-1.5">
                        <Label htmlFor="cf-filter-min">{t('customFields.filter.from')}</Label>
                        <Input id="cf-filter-min" type={kind} inputMode={kind === 'text' ? 'decimal' : undefined} value={get('min')} onChange={(e) => set('min', e.target.value)} />
                    </div>
                    <div className="grid gap-1.5">
                        <Label htmlFor="cf-filter-max">{t('customFields.filter.to')}</Label>
                        <Input id="cf-filter-max" type={kind} inputMode={kind === 'text' ? 'decimal' : undefined} value={get('max')} onChange={(e) => set('max', e.target.value)} />
                    </div>
                </div>
            );
        }
        case 'boolean':
            return (
                <div className="flex gap-2" role="group" aria-label={fieldLabel(d, lang)}>
                    {(['', 'true', 'false'] as const).map((v) => (
                        <Button key={v} type="button" size="sm" variant={get('eq') === v ? 'default' : 'outline'} onClick={() => set('eq', v)}>
                            {v === '' ? t('customFields.filter.any') : v === 'true' ? t('customFields.yes') : t('customFields.no')}
                        </Button>
                    ))}
                </div>
            );
        case 'choice':
        case 'multi_choice': {
            const chosen = get('eq') ? get('eq').split('|') : [];
            return (
                <div className="grid gap-1.5">
                    <span className="text-xs text-muted-foreground">{t('customFields.filter.one_of')}</span>
                    <div className="flex flex-wrap gap-1.5">
                        {d.options?.map((o) => {
                            const on = chosen.includes(o.value);
                            return (
                                <button key={o.value} type="button" aria-pressed={on}
                                    onClick={() => set('eq', (on ? chosen.filter((x) => x !== o.value) : [...chosen, o.value]).join('|'))}
                                    className={cn('inline-flex h-8 items-center gap-1.5 rounded-full border px-3 text-sm', on ? 'border-primary bg-primary/10 font-medium' : 'text-muted-foreground hover:bg-muted')}>
                                    {o.color && <span aria-hidden className="size-2.5 rounded-full border" style={{ background: o.color }} />}
                                    {optionLabel(o, lang)}
                                </button>
                            );
                        })}
                    </div>
                </div>
            );
        }
        case 'link':
            return (
                <div className="grid gap-1.5">
                    <Label>{t('customFields.filter.is')}</Label>
                    <CustomFieldInput def={d} value={get('eq') ? Number(get('eq')) : null} onChange={(v) => set('eq', v == null ? '' : String(v))} lang={lang} compact />
                </div>
            );
    }
    return (
        <div className="grid gap-1.5">
            <Label htmlFor="cf-filter-text">{t('customFields.filter.contains')}</Label>
            <Input id="cf-filter-text" value={get('eq')} onChange={(e) => set('eq', e.target.value)} />
        </div>
    );
}

/** The filters in force, each a chip that takes it away. */
export function ActiveCustomFilters({ list }: { list: ListState }) {
    const { t } = useTranslation();
    if (!list.active) return null;
    const describe = (f: CustomFilter) => {
        const d = list.defs.find((x) => x.key === f.key);
        if (!d) return f.key;
        const label = fieldLabel(d, list.lang);
        if (f.op === 'min') return `${label} ≥ ${f.value}`;
        if (f.op === 'max') return `${label} ≤ ${f.value}`;
        if (d.type === 'choice' || d.type === 'multi_choice') {
            return `${label}: ${f.value.split('|').map((v) => formatValue({ ...d, type: 'choice' }, v, list.lang)).join(t('customFields.filter.or'))}`;
        }
        if (d.type === 'boolean') return `${label}: ${f.value === 'true' ? t('customFields.yes') : t('customFields.no')}`;
        if (d.type === 'link') return `${label}: #${f.value}`;
        return `${label} ${t('customFields.filter.contains_short')} “${f.value}”`;
    };
    return (
        <div className="flex flex-wrap items-center gap-2" aria-label={t('customFields.filter.active')}>
            {list.filters.map((f) => (
                <span key={`${f.key}.${f.op}`} className="inline-flex items-center gap-1 rounded-full border bg-muted/40 py-0.5 pl-3 pr-1 text-xs">
                    {describe(f)}
                    <button type="button" className="rounded-full p-0.5 hover:bg-muted" onClick={() => list.setFilter(f.key, f.op, '')}
                        aria-label={t('customFields.filter.remove', { what: describe(f) })}>
                        <X className="size-3" />
                    </button>
                </span>
            ))}
            <button type="button" className="text-xs text-muted-foreground underline-offset-2 hover:underline" onClick={list.clearFilters}>
                {t('customFields.filter.clear_all')}
            </button>
        </div>
    );
}

/** A custom column's header: its label, sorting the list on the server when clicked. */
export function CustomSortHead({ d, list, className, children }: { d: CustomFieldDef; list: ListState; className?: string; children?: ReactNode }) {
    const { t } = useTranslation();
    const sortable = d.type !== 'multi_choice' && d.type !== 'long_text';
    const active = list.sort?.key === d.key;
    const Icon = !active ? ArrowUpDown : list.sort?.desc ? ArrowDown : ArrowUp;
    const label = children ?? fieldLabel(d, list.lang);
    if (!sortable) return <TableHead className={className}>{label}</TableHead>;
    return (
        <TableHead className={className} aria-sort={active ? (list.sort?.desc ? 'descending' : 'ascending') : 'none'}>
            <button type="button" onClick={() => list.toggleSort(d.key)} className="inline-flex items-center gap-1 hover:text-foreground"
                title={t('customFields.sort_by', { what: fieldLabel(d, list.lang) })}>
                {label}{d.unit ? <span className="text-muted-foreground"> ({d.unit})</span> : null}
                <Icon className={cn('size-4', active ? 'text-foreground' : 'text-muted-foreground/60')} aria-hidden />
            </button>
        </TableHead>
    );
}
