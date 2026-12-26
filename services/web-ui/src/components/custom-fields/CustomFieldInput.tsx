import { useEffect, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Check, ChevronsUpDown, Lock, X } from '@/components/icons';
import { customFieldsApi, type CustomEntity, type CustomFieldDef } from '@/api/customFields';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Switch } from '@/components/ui/switch';
import { Button } from '@/components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { cn } from '@/lib/utils';
import { fromLocalDateTime, isEmpty, optionColor, optionLabel, parseNumber, toLocalDateTime } from '@/lib/customFields';
import { NativeSelect } from '@/components/ui/native-select';

/**
 * The control of one custom field, by its type: a text, a number with its
 * unit, a switch, a date, a choice with its colours, chips for a multiple
 * choice, a search for a link. value is the stored form (a number, "2026-
 * 03-01", ["a","b"], an id); onChange answers the same form, null to clear.
 */
export function CustomFieldInput({ def, value, onChange, disabled, invalid, id, lang, describedBy, compact }: {
    def: CustomFieldDef;
    value: unknown;
    onChange: (v: unknown) => void;
    disabled?: boolean;
    invalid?: boolean;
    id?: string;
    lang: string;
    describedBy?: string;
    /** Larger touch targets off (lists, filters). */
    compact?: boolean;
}) {
    const { t } = useTranslation();
    const aria = { id, 'aria-invalid': invalid || undefined, 'aria-describedby': describedBy, disabled };
    const ring = invalid ? 'border-status-critical focus-visible:ring-status-critical' : '';
    switch (def.type) {
        case 'long_text':
            return <Textarea {...aria} className={ring} rows={3} value={(value as string) ?? ''} onChange={(e) => onChange(e.target.value)} />;
        case 'number':
        case 'integer':
            return <NumberInput def={def} value={value} onChange={onChange} aria={aria} className={ring} />;
        case 'boolean':
            return (
                <div className="flex min-h-9 items-center gap-3">
                    <Switch id={id} checked={value === true} disabled={disabled} aria-describedby={describedBy}
                        onCheckedChange={(v) => onChange(v)} />
                    <span className="text-sm text-muted-foreground">{value === true ? t('customFields.yes') : value === false ? t('customFields.no') : t('customFields.not_set')}</span>
                    {value !== undefined && value !== null && !disabled && !def.required && (
                        <button type="button" className="text-xs text-muted-foreground underline-offset-2 hover:underline" onClick={() => onChange(null)}>
                            {t('customFields.clear')}
                        </button>
                    )}
                </div>
            );
        case 'date':
            return <Input {...aria} className={ring} type="date" value={(value as string) ?? ''} onChange={(e) => onChange(e.target.value || null)} />;
        case 'datetime':
            return <Input {...aria} className={ring} type="datetime-local" value={toLocalDateTime(value)}
                onChange={(e) => onChange(fromLocalDateTime(e.target.value))} />;
        case 'choice':
            return (
                <div className="relative">
                    {(() => {
                        const o = def.options?.find((x) => x.value === value);
                        return o?.color ? <Swatch color={o.color} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2" /> : null;
                    })()}
                    <NativeSelect {...aria} className={cn('w-full', ring, def.options?.some((o) => o.value === value && o.color) && 'pl-8')} value={(value as string) ?? ''}
                        onChange={(e) => onChange(e.target.value || null)}>
                        <option value="">{def.required ? t('customFields.choose') : t('customFields.none')}</option>
                        {def.options?.map((o) => <option key={o.value} value={o.value}>{optionLabel(o, lang)}</option>)}
                    </NativeSelect>
                </div>
            );
        case 'multi_choice': {
            const chosen = Array.isArray(value) ? (value as string[]) : [];
            const toggle = (v: string) => {
                const next = chosen.includes(v) ? chosen.filter((x) => x !== v) : [...chosen, v];
                const ordered = (def.options ?? []).map((o) => o.value).filter((x) => next.includes(x));
                onChange(ordered.length ? ordered : null);
            };
            return (
                <div id={id} role="group" aria-describedby={describedBy} className={cn('flex flex-wrap gap-2', invalid && 'rounded-md p-1 ring-1 ring-status-critical')}>
                    {def.options?.map((o) => {
                        const on = chosen.includes(o.value);
                        return (
                            <button key={o.value} type="button" aria-pressed={on} disabled={disabled} onClick={() => toggle(o.value)}
                                className={cn('inline-flex items-center gap-2 rounded-md border bg-card px-3 text-sm transition-colors disabled:opacity-60',
                                    compact ? 'h-8' : 'min-h-9 max-sm:min-h-11', on ? 'border-primary font-medium' : 'border-input hover:bg-muted')}>
                                {o.color && <Swatch color={o.color} />}
                                {optionLabel(o, lang)}
                                {on && <Check className="size-4 text-primary" aria-hidden />}
                            </button>
                        );
                    })}
                </div>
            );
        }
        case 'link':
            return <LinkPicker entity={(def.link_entity || 'lot') as CustomEntity} value={value} onChange={onChange} disabled={disabled} invalid={invalid} id={id} describedBy={describedBy} />;
        case 'url':
            return <Input {...aria} className={ring} type="url" inputMode="url" placeholder="https://" value={(value as string) ?? ''} onChange={(e) => onChange(e.target.value)} />;
        case 'email':
            return <Input {...aria} className={ring} type="email" inputMode="email" placeholder={t('customFields.email_placeholder')} value={(value as string) ?? ''} onChange={(e) => onChange(e.target.value)} />;
    }
    return <Input {...aria} className={ring} value={(value as string) ?? ''} onChange={(e) => onChange(e.target.value)} />;
}

/**
 * A number typed the Italian way (1.234,5) or the English one: the text
 * stays as typed while it is being written, the value is the number.
 */
function NumberInput({ def, value, onChange, aria, className }: {
    def: CustomFieldDef; value: unknown; onChange: (v: unknown) => void;
    aria: Record<string, unknown>; className?: string;
}) {
    const { i18n } = useTranslation();
    const shown = (v: unknown) => (isEmpty(v) ? '' : i18n.language.startsWith('en') ? String(v) : String(v).replace('.', ','));
    const [text, setText] = useState(() => shown(value));
    const [seen, setSeen] = useState(value);
    if (value !== seen) {
        // Only a change of the value from outside (a reset, a default)
        // rewrites the text being typed.
        setSeen(value);
        const v = isEmpty(value) ? null : Number(value);
        if (parseNumber(text) !== v && String(value) !== text) setText(shown(value));
    }
    return (
        <div className="flex">
            <Input {...aria} inputMode={def.type === 'integer' ? 'numeric' : 'decimal'} value={text}
                className={cn(def.unit && 'rounded-r-none', className)}
                onChange={(e) => {
                    setText(e.target.value);
                    const n = parseNumber(e.target.value);
                    onChange(e.target.value.trim() === '' ? null : n ?? e.target.value);
                }} />
            {def.unit && <span className="inline-flex items-center rounded-r-md border border-l-0 bg-muted px-3 text-sm text-muted-foreground">{def.unit}</span>}
        </div>
    );
}

/** A record of another entity, searched by its code. */
export function LinkPicker({ entity, value, onChange, disabled, invalid, id, describedBy }: {
    entity: CustomEntity; value: unknown; onChange: (v: unknown) => void; disabled?: boolean; invalid?: boolean; id?: string; describedBy?: string;
}) {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    const [q, setQ] = useState('');
    const [debounced, setDebounced] = useState('');
    useEffect(() => {
        const h = setTimeout(() => setDebounced(q), 250);
        return () => clearTimeout(h);
    }, [q]);
    const current = isEmpty(value) ? null : Number(value);
    const { data: chosen } = useQuery({
        queryKey: ['cf-link-label', entity, current],
        queryFn: () => customFieldsApi.lookup(entity, '', [current as number]),
        enabled: current !== null,
        staleTime: 60_000,
    });
    const { data: list = [], isFetching } = useQuery({
        queryKey: ['cf-link-search', entity, debounced],
        queryFn: () => customFieldsApi.lookup(entity, debounced),
        enabled: open,
        staleTime: 15_000,
    });
    const label = useMemo(() => chosen?.find((x) => x.id === current)?.label ?? (current !== null ? `#${current}` : ''), [chosen, current]);
    return (
        <div className="flex gap-1">
            <Popover open={open} onOpenChange={setOpen}>
                <PopoverTrigger asChild>
                    <Button id={id} type="button" variant="outline" role="combobox" aria-expanded={open} aria-describedby={describedBy} disabled={disabled}
                        className={cn('w-full min-w-0 flex-1 justify-between border-input font-normal', !label && 'text-muted-foreground', invalid && 'border-status-critical')}>
                        <span className="truncate">{label || t('customFields.link_pick', { what: t(`customFields.entity.${entity}`) })}</span>
                        <ChevronsUpDown className="size-4 shrink-0 opacity-50" aria-hidden />
                    </Button>
                </PopoverTrigger>
                <PopoverContent className="w-(--radix-popover-trigger-width) min-w-64 p-2" align="start">
                    <Input autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('customFields.link_search')} className="mb-2"
                        aria-label={t('customFields.link_search')} />
                    <ul role="listbox" className="max-h-64 overflow-y-auto">
                        {list.length === 0 && (
                            <li className="px-2 py-3 text-center text-sm text-muted-foreground">{isFetching ? t('customFields.searching') : t('customFields.link_none')}</li>
                        )}
                        {list.map((it) => (
                            <li key={it.id}>
                                <button type="button" role="option" aria-selected={it.id === current}
                                    className="flex w-full items-center gap-2 rounded px-2 py-2 text-left text-sm hover:bg-muted"
                                    onClick={() => { onChange(it.id); setOpen(false); }}>
                                    <Check className={cn('size-4', it.id === current ? 'opacity-100' : 'opacity-0')} aria-hidden />
                                    <span className="font-medium">{it.label}</span>
                                    {it.extra && <span className="truncate text-muted-foreground">{it.extra}</span>}
                                </button>
                            </li>
                        ))}
                    </ul>
                </PopoverContent>
            </Popover>
            {current !== null && !disabled && (
                <Button type="button" variant="ghost" size="icon" className="shrink-0" onClick={() => onChange(null)} aria-label={t('customFields.clear')}>
                    <X className="size-4" />
                </Button>
            )}
        </div>
    );
}

/** The colour of a choice, beside its name: never the only way to tell it. */
export function Swatch({ color, className }: { color: string; className?: string }) {
    return <span aria-hidden className={cn('size-3 shrink-0 rounded-sm border border-foreground/15', className)} style={{ background: optionColor(color) }} />;
}

/** A choice where it is read: its colour, if it has one, and its name. */
export function OptionChip({ label, color, className }: { label: string; color?: string; className?: string }) {
    return (
        <span className={cn('inline-flex max-w-full items-center gap-1.5 rounded-sm border bg-card px-2 py-0.5 text-xs font-medium', className)}>
            {color && <Swatch color={color} className="size-2.5" />}<span className="truncate">{label}</span>
        </span>
    );
}

export function LockNote({ text }: { text: string }) {
    return <span className="inline-flex items-center gap-1 text-xs text-muted-foreground"><Lock className="size-3" aria-hidden />{text}</span>;
}
