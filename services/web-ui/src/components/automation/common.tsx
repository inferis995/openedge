// Shared pieces of the building automation pages: a tag picker, a value
// input of the program's type, the log's table.
import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Search, X } from '@/components/icons';

import type { EnumOption, ProgramValue, Run, ValueType } from '@/api/automation';
import { useOrgTags } from './useOrgTags';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RUN_TONE } from '@/lib/automation';

/** One tag chosen from the organization's, by search. */
export function TagPicker({ value, onChange, placeholder }: { value?: number; onChange: (id: number) => void; placeholder?: string }) {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    const [q, setQ] = useState('');
    const { data: tags = [] } = useOrgTags();
    const selected = tags.find((tg) => tg.id === value);
    const shown = useMemo(() => {
        const s = q.trim().toLowerCase();
        return tags.filter((tg) => !s || (tg.alias ?? '').toLowerCase().includes(s) || (tg.code ?? '').toLowerCase().includes(s) || String(tg.id) === s).slice(0, 100);
    }, [tags, q]);
    return (
        <Popover open={open} onOpenChange={setOpen}>
            <PopoverTrigger asChild>
                <Button type="button" variant="outline" className="w-full justify-start font-normal truncate">
                    {selected ? `${selected.alias || selected.code} (${selected.data_type})` : value ? `t${value}` : (placeholder ?? t('auto.choose_tag'))}
                </Button>
            </PopoverTrigger>
            <PopoverContent className="w-[360px] p-2" align="start">
                <div className="relative mb-2">
                    <Search size={16} className="absolute left-2 top-3 text-muted-foreground" />
                    <Input autoFocus className="pl-7" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('auto.search_tag')} />
                </div>
                <div className="max-h-64 overflow-y-auto">
                    {shown.map((tg) => (
                        <button key={tg.id} type="button" className="flex w-full justify-between rounded px-2 py-1.5 text-left text-sm hover:bg-accent"
                            onClick={() => { onChange(tg.id); setOpen(false); setQ(''); }}>
                            <span className="truncate">{tg.alias || tg.code}
                                <span className="ml-2 text-xs text-muted-foreground">{tg.gateway_name} · {tg.driver_type} · {tg.data_type}</span>
                            </span>
                            <span className="font-mono text-xs text-muted-foreground">t{tg.id}</span>
                        </button>
                    ))}
                </div>
            </PopoverContent>
        </Popover>
    );
}

/** Several tags: chips and a picker to add one. */
export function TagsField({ value, onChange }: { value: number[]; onChange: (ids: number[]) => void }) {
    const { data: tags = [] } = useOrgTags();
    const { t } = useTranslation();
    return (
        <div className="grid gap-2">
            <div className="flex flex-wrap gap-1">
                {value.map((id) => {
                    const tg = tags.find((x) => x.id === id);
                    return (
                        <span key={id} className="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-xs">
                            {tg ? `${tg.alias || tg.code} · ${tg.data_type}` : `t${id}`}
                            <button type="button" aria-label={t('common.delete')} onClick={() => onChange(value.filter((x) => x !== id))}><X size={16} /></button>
                        </span>
                    );
                })}
            </div>
            <TagPicker onChange={(id) => !value.includes(id) && onChange([...value, id])} placeholder={t('auto.add_tag')} />
        </div>
    );
}

/** A value input of the program's type. */
export function ValueInput({ type, value, options, onChange, className }: {
    type: ValueType; value: ProgramValue | null | undefined; options?: EnumOption[]; onChange: (v: ProgramValue) => void; className?: string;
}) {
    const { t } = useTranslation();
    if (type === 'bool') {
        return (
            <Select value={value === true ? 'true' : value === false ? 'false' : ''} onValueChange={(v) => onChange(v === 'true')}>
                <SelectTrigger className={className}><SelectValue placeholder="—" /></SelectTrigger>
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
                <SelectTrigger className={className}><SelectValue placeholder="—" /></SelectTrigger>
                <SelectContent>
                    {(options ?? []).map((o) => <SelectItem key={o.value} value={String(o.value)}>{o.label}</SelectItem>)}
                </SelectContent>
            </Select>
        );
    }
    if (type === 'number') {
        return <Input type="number" step="any" className={className} value={typeof value === 'number' && Number.isFinite(value) ? value : ''}
            onChange={(e) => onChange(e.target.value === '' ? NaN : Number(e.target.value))} />;
    }
    return <Input className={className} value={typeof value === 'string' ? value : ''} maxLength={256} onChange={(e) => onChange(e.target.value)} />;
}

/** The execution log. */
export function RunsTable({ runs, showRef = false }: { runs: Run[]; showRef?: boolean }) {
    const { t, i18n } = useTranslation();
    if (runs.length === 0) return <p className="text-sm text-muted-foreground">{t('auto.log_empty')}</p>;
    return (
        <div className="overflow-x-auto">
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('auto.log_at')}</TableHead>
                        {showRef && <TableHead>{t('auto.log_what')}</TableHead>}
                        <TableHead>{t('auto.log_trigger')}</TableHead>
                        <TableHead>{t('auto.log_by')}</TableHead>
                        <TableHead>{t('auto.log_value')}</TableHead>
                        <TableHead>{t('auto.log_status')}</TableHead>
                        <TableHead>{t('auto.log_results')}</TableHead>
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {runs.map((r) => (
                        <TableRow key={r.id}>
                            <TableCell className="whitespace-nowrap text-xs">{new Date(r.at).toLocaleString(i18n.language)}
                                {r.scheduled_at && <div className="text-muted-foreground">{t('auto.log_due', { at: new Date(r.scheduled_at).toLocaleTimeString(i18n.language) })}</div>}
                            </TableCell>
                            {showRef && <TableCell className="text-xs">{t(`auto.kind_${r.kind}`)} · {r.ref_name}</TableCell>}
                            <TableCell className="text-xs">{t(`auto.trigger_${r.trigger}`, { defaultValue: r.trigger })}</TableCell>
                            <TableCell className="text-xs">{r.actor}</TableCell>
                            <TableCell className="text-xs font-mono">{r.value === undefined || r.value === null ? '—' : String(r.value)}</TableCell>
                            <TableCell><StatusBadge tone={RUN_TONE[r.status] ?? 'neutral'}>{t(`auto.status_${r.status}`, { defaultValue: r.status })}</StatusBadge></TableCell>
                            <TableCell className="text-xs">
                                {r.results.map((x, i) => (
                                    <div key={i} className={x.ok ? '' : 'text-status-critical'}>
                                        {x.alias || `t${x.tag_id}`} = {String(x.value)} {x.ok ? '✓' : `✗ ${x.error ?? ''}`}
                                    </div>
                                ))}
                                {r.detail && <div className="text-muted-foreground">{r.detail}</div>}
                            </TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </div>
    );
}
