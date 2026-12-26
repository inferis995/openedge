// Shared pieces of the building automation pages: a tag picker, a value
// input of the program's type, the log's table.
import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ChevronDown, X } from '@/components/icons';

import type { EnumOption, ProgramValue, Run, ValueType, WriteResult } from '@/api/automation';
import { useOrgTags } from './useOrgTags';
import { useValueText } from './useValueText';
import { Button } from '@/components/ui/button';
import { SearchInput } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RUN_TONE, runNote } from '@/lib/automation';
import { driverLabel } from '@/lib/gatewayDrivers';
import { fmtWhen } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';

const SHOWN = 100;

const kindOf = (dataType?: string): ValueType => (dataType === 'BOOL' ? 'bool' : dataType?.includes('STRING') ? 'text' : 'number');

/** One tag chosen from the organization's, by search. */
export function TagPicker({ value, onChange, placeholder, id, label }: { value?: number; onChange: (id: number) => void; placeholder?: string; id?: string; label?: string }) {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    const [q, setQ] = useState('');
    const { data: tags = [], isLoading } = useOrgTags();
    const selected = tags.find((tg) => tg.id === value);
    const found = useMemo(() => {
        const s = q.trim().toLowerCase();
        return tags.filter((tg) => !s || (tg.alias ?? '').toLowerCase().includes(s) || (tg.code ?? '').toLowerCase().includes(s) || String(tg.id) === s);
    }, [tags, q]);
    const text = selected ? selected.alias || selected.code : value ? t('auto.tag_n', { id: value }) : (placeholder ?? t('auto.choose_tag'));
    return (
        <Popover open={open} onOpenChange={setOpen}>
            <PopoverTrigger asChild>
                <Button id={id} aria-label={label && `${label}: ${text}`} type="button" variant="outline" className="w-full min-w-0 justify-between gap-2 px-3 font-normal">
                    <span className={cn('truncate', !value && 'text-muted-foreground')}>
                        {text}
                    </span>
                    <ChevronDown size={16} className="shrink-0 text-muted-foreground" aria-hidden />
                </Button>
            </PopoverTrigger>
            <PopoverContent className="w-[min(24rem,calc(100vw-2rem))] p-0" align="start">
                <div className="border-b p-2">
                    <SearchInput autoFocus className="sm:w-full" value={q} onValueChange={setQ} placeholder={t('auto.search_tag')} />
                </div>
                <div className="max-h-72 overflow-y-auto p-1">
                    {found.length === 0 && !isLoading && <p className="px-3 py-6 text-center text-sm text-muted-foreground">{t('auto.no_tag_found')}</p>}
                    {found.slice(0, SHOWN).map((tg) => (
                        <button key={tg.id} type="button" aria-current={tg.id === value || undefined}
                            className="flex w-full items-center gap-3 rounded-sm px-2 py-1.5 text-left text-sm hover:bg-accent focus-visible:-outline-offset-2 aria-[current]:bg-accent aria-[current]:font-medium"
                            onClick={() => { onChange(tg.id); setOpen(false); setQ(''); }}>
                            <span className="min-w-0 flex-1">
                                <span className="block truncate">{tg.alias || tg.code}</span>
                                <span className="block truncate text-xs font-normal text-muted-foreground">
                                    {[tg.gateway_name, tg.driver_type && driverLabel(tg.driver_type)].filter(Boolean).join(', ')}
                                </span>
                            </span>
                            <span className="shrink-0 text-xs font-normal text-muted-foreground">{t(`auto.type_${kindOf(tg.data_type)}`)}</span>
                        </button>
                    ))}
                    {found.length > SHOWN && <p className="px-2 py-2 text-xs text-muted-foreground">{t('auto.more_tags', { shown: SHOWN, total: found.length })}</p>}
                </div>
            </PopoverContent>
        </Popover>
    );
}

/** Several tags: their names, each with its way out, and a picker to add one. */
export function TagsField({ value, onChange }: { value: number[]; onChange: (ids: number[]) => void }) {
    const { data: tags = [] } = useOrgTags();
    const { t } = useTranslation();
    const nameOf = (id: number) => {
        const tg = tags.find((x) => x.id === id);
        return tg ? tg.alias || tg.code : t('auto.tag_n', { id });
    };
    return (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-2">
            {value.length > 0 && (
                <ul className="flex flex-wrap gap-2">
                    {value.map((id) => (
                        <li key={id} className="inline-flex max-w-full items-center rounded-md border bg-card pl-2.5 text-sm">
                            <span className="min-w-0 truncate">{nameOf(id)}</span>
                            <IconButton icon={X} size="sm" className="text-muted-foreground" label={t('auto.remove_tag', { name: nameOf(id) })} onClick={() => onChange(value.filter((x) => x !== id))} />
                        </li>
                    ))}
                </ul>
            )}
            <TagPicker onChange={(id) => !value.includes(id) && onChange([...value, id])} placeholder={t('auto.add_tag')} />
        </div>
    );
}

/** A value input of the program's type. */
export function ValueInput({ type, value, options, onChange, className, id }: {
    type: ValueType; value: ProgramValue | null | undefined; options?: EnumOption[]; onChange: (v: ProgramValue) => void; className?: string; id?: string;
}) {
    const { t } = useTranslation();
    const label = id ? undefined : t('auto.value');
    if (type === 'bool') {
        return (
            <Select value={value === true ? 'true' : value === false ? 'false' : ''} onValueChange={(v) => onChange(v === 'true')}>
                <SelectTrigger id={id} aria-label={label} className={className}><SelectValue placeholder="–" /></SelectTrigger>
                <SelectContent>
                    <SelectItem value="true">{t('auto.on')}</SelectItem>
                    <SelectItem value="false">{t('auto.off')}</SelectItem>
                </SelectContent>
            </Select>
        );
    }
    if (type === 'enum') {
        return (
            <Select value={typeof value === 'number' ? String(value) : ''} onValueChange={(v) => onChange(Number(v))}>
                <SelectTrigger id={id} aria-label={label} className={className}><SelectValue placeholder="–" /></SelectTrigger>
                <SelectContent>
                    {(options ?? []).map((o) => <SelectItem key={o.value} value={String(o.value)}>{o.label || o.value}</SelectItem>)}
                </SelectContent>
            </Select>
        );
    }
    if (type === 'number') {
        return <Input id={id} aria-label={label} type="number" step="any" className={cn('text-right', className)} value={typeof value === 'number' && Number.isFinite(value) ? value : ''}
            onChange={(e) => onChange(e.target.value === '' ? NaN : Number(e.target.value))} />;
    }
    return <Input id={id} aria-label={label} className={className} value={typeof value === 'string' ? value : ''} maxLength={256} onChange={(e) => onChange(e.target.value)} />;
}

/** A note or an error of the engine in the reader's words, as it is when it is not a known one. */
function useNote() {
    const { t } = useTranslation();
    return (text?: string) => {
        const n = runNote(text);
        if (n === null || typeof n === 'string') return n ?? '';
        const { until, reason, ...rest } = n.params;
        const key = n.key === 'detail_forced' && reason ? 'detail_forced_why' : n.key;
        return t(`auto.${key}`, { ...rest, count: rest.n === undefined ? undefined : Number(rest.n), reason, until: until && fmtWhen(until) });
    };
}

/** What happened to each tag of a run: the refused ones always, with their reason said once; the written ones in short. */
function RunResults({ results, format }: { results: WriteResult[]; format: (v: ProgramValue | null | undefined) => string }) {
    const { t } = useTranslation();
    const note = useNote();
    const [all, setAll] = useState(false);
    const good = results.filter((x) => x.ok);
    const bad = new Map<string, WriteResult[]>();
    for (const x of results) if (!x.ok) bad.set(x.error ?? '', [...(bad.get(x.error ?? '') ?? []), x]);
    const line = (x: WriteResult) => {
        const scene = /^scene (\d+)$/.exec(x.alias ?? '');
        return `${scene ? t('auto.scene_n', { id: scene[1] }) : x.alias || t('auto.tag_n', { id: x.tag_id })}: ${format(x.value)}`;
    };
    const shown = all ? good : good.slice(0, bad.size ? 0 : 2);
    return (
        <>
            {[...bad].map(([why, list]) => (
                <span key={why} className="block">
                    {list.map((x, i) => <span key={i} className="block">{line(x)}</span>)}
                    <span className="block text-xs text-status-critical">{why ? t('auto.not_written_why', { why: note(why) }) : t('auto.not_written')}</span>
                </span>
            ))}
            {shown.map((x, i) => <span key={`g${i}`} className="block">{line(x)}</span>)}
            {good.length > shown.length && (
                <button type="button" className="text-primary hover:underline" onClick={() => setAll(true)}>{t('auto.more_written', { count: good.length - shown.length })}</button>
            )}
        </>
    );
}

/** The execution log. `format` reads the values as the schedule they belong to does. */
export function RunsTable({ runs, showRef = false, format }: { runs: Run[]; showRef?: boolean; format?: (v: ProgramValue | null | undefined) => string }) {
    const { t, i18n } = useTranslation();
    const plain = useValueText();
    const note = useNote();
    const fmt = format ?? plain;
    if (runs.length === 0) return <p className="px-4 py-8 text-center text-sm text-muted-foreground">{t('auto.log_empty')}</p>;
    const time = (iso: string) => new Date(iso).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' });
    return (
        <Table>
            <TableHeader>
                <TableRow>
                    <TableHead>{t('auto.log_at')}</TableHead>
                    {showRef && <TableHead>{t('auto.log_what')}</TableHead>}
                    <TableHead>{t('auto.log_trigger')}</TableHead>
                    <TableHead>{t('auto.log_value')}</TableHead>
                    <TableHead>{t('auto.log_status')}</TableHead>
                    <TableHead>{t('auto.log_results')}</TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                {runs.map((r) => {
                    const late = r.scheduled_at && Math.abs(Date.parse(r.at) - Date.parse(r.scheduled_at)) > 60_000;
                    return (
                        <TableRow key={r.id}>
                            <TableCell className="whitespace-nowrap">
                                <span className="block" title={new Date(r.at).toLocaleString(i18n.language)}>{fmtWhen(r.at)}
                                    {late && r.scheduled_at && <span className="block text-xs text-muted-foreground">{t('auto.log_due', { at: time(r.scheduled_at) })}</span>}</span>
                            </TableCell>
                            {showRef && (
                                <TableCell>
                                    <span className="block"><span className="font-medium">{r.ref_name}</span>
                                        <span className="block text-xs text-muted-foreground">{t(`auto.kind_${r.kind}`)}</span></span>
                                </TableCell>
                            )}
                            <TableCell>
                                <span className="block first-letter:uppercase">{t(`auto.trigger_${r.trigger}`, { defaultValue: r.trigger })}
                                    {r.actor && r.actor !== 'schedule' && <span className="block text-xs text-muted-foreground">{r.actor}</span>}</span>
                            </TableCell>
                            <TableCell>{fmt(r.value)}</TableCell>
                            <TableCell><StatusBadge tone={RUN_TONE[r.status] ?? 'neutral'}>{t(`auto.status_${r.status}`, { defaultValue: r.status })}</StatusBadge></TableCell>
                            <TableCell>
                                <span className="block">
                                    <RunResults results={r.results ?? []} format={fmt} />
                                    {note(r.detail) && <span className="block text-xs text-muted-foreground">{note(r.detail)}</span>}
                                    {!note(r.detail) && !(r.results ?? []).length && '–'}
                                </span>
                            </TableCell>
                        </TableRow>
                    );
                })}
            </TableBody>
        </Table>
    );
}
