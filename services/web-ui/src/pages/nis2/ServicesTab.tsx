import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Boxes, Download, Plus } from '@/components/icons';
import { nis2RegistersApi, type Category, type Service, type ServiceInput, type Settings } from '@/api/nis2Registers';
import { Button } from '@/components/ui/button';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { download } from '@/lib/otAssets';
import type { StatusTone } from '@/lib/status';
import { Check, Field, RecordDialog, Refs } from './common';
import { SELECT, SELECT_FILTER, useLang, useText, useWrite, type TabProps } from './shared';
import { NativeSelect } from '@/components/ui/native-select';

const TONE: Record<Category, StatusTone> = { high: 'critical', medium: 'warning', low: 'info', minimal: 'neutral' };
const NEW_LEVEL = '__new__';
const hours = (n: number | null) => (n === null ? '—' : `${n} h`);

/** Servizi e attività: the entity's activities by ACN macro-area, with how much an interruption matters. */
export function ServicesTab({ org, manager, meta, open, setOpen, settings }: TabProps & { settings: Settings }) {
    const { t } = useTranslation();
    const lang = useLang();
    const tx = useText();
    const [cat, setCat] = useState('');
    const [q, setQ] = useState('');
    const list = useQuery({ queryKey: ['nis2reg', 'services', org], queryFn: () => nis2RegistersApi.services(org) });
    const catName = (c: string) => tx(meta.catalog.categories.find((x) => x.key === c)?.title);
    const needle = q.toLowerCase();
    const all = list.data ?? [];
    const current = all.find((x) => String(x.id) === open);
    const rows = all.filter((s) => (!cat || (s.category || s.preassigned) === cat) && (!needle || `${s.name} ${s.description}`.toLowerCase().includes(needle)));
    const get = async (columns: 'acn' | 'full') => {
        try { download(await nis2RegistersApi.exportServices(org, columns, lang), 'nis2-services.csv'); } catch (e) { showApiError(e, t('nis2reg.download_failed')); }
    };
    return (
        <div className="space-y-3">
            <p className="text-sm text-muted-foreground">{t('nis2reg.srv.intro')}</p>
            <Refs refs={[meta.catalog.macro_ref]} catalog={meta.catalog} />
            <div className="flex flex-wrap items-center gap-2">
                <NativeSelect aria-label={t('nis2reg.srv.category')} className={SELECT_FILTER} value={cat} onChange={(e) => setCat(e.target.value)}>
                    <option value="">{t('nis2reg.srv.all_categories')}</option>
                    {meta.catalog.categories.map((c) => <option key={c.key} value={c.key}>{tx(c.title)}</option>)}
                </NativeSelect>
                <Input className="w-56" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('nis2reg.search')} aria-label={t('nis2reg.search')} />
                <div className="ml-auto flex flex-wrap gap-2">
                    <DropdownMenu>
                        <DropdownMenuTrigger asChild><Button variant="outline" size="sm"><Download className="mr-1 size-4" aria-hidden />{t('nis2reg.export')}</Button></DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                            <DropdownMenuItem onClick={() => void get('acn')}>{t('nis2reg.srv.export_acn')}</DropdownMenuItem>
                            <DropdownMenuItem onClick={() => void get('full')}>{t('nis2reg.export_full')}</DropdownMenuItem>
                        </DropdownMenuContent>
                    </DropdownMenu>
                    {manager && <Button size="sm" onClick={() => setOpen('new')}><Plus className="mr-1 size-4" aria-hidden />{t('nis2reg.srv.new')}</Button>}
                </div>
            </div>
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? <EmptyState icon={Boxes} title={t('nis2reg.srv.empty')} description={t('nis2reg.srv.empty_help')} /> : (
                    <div className="overflow-x-auto rounded-md border"><Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2reg.srv.one')}</TableHead><TableHead>{t('nis2reg.srv.macro')}</TableHead><TableHead>{t('nis2reg.srv.category')}</TableHead>
                            <TableHead className="hidden md:table-cell">RTO / RPO</TableHead><TableHead className="hidden md:table-cell">{t('nis2reg.srv.level')}</TableHead><TableHead className="hidden lg:table-cell">{t('nis2reg.srv.sites')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((s) => {
                            const c = s.category || s.preassigned;
                            return (
                                <TableRow key={s.id} className="cursor-pointer" onClick={() => setOpen(s.id)}>
                                    <TableCell className="min-w-56"><button type="button" className="text-left font-medium hover:underline" onClick={(e) => { e.stopPropagation(); setOpen(s.id); }}>{s.name}</button>
                                        {s.description && <div className="line-clamp-2 text-xs text-muted-foreground">{s.description}</div>}</TableCell>
                                    <TableCell className="text-sm">{tx(meta.catalog.macro_areas.find((m) => m.key === s.macro_area)?.title) || '—'}</TableCell>
                                    <TableCell>{c ? <StatusBadge tone={TONE[c]}>{catName(c)}</StatusBadge> : '—'}
                                        {s.category && s.preassigned && s.category !== s.preassigned && <div className="text-xs text-muted-foreground">{t('nis2reg.srv.changed_from', { category: catName(s.preassigned) })}</div>}</TableCell>
                                    <TableCell className="hidden text-sm tabular-nums md:table-cell">{hours(s.rto_hours)} / {hours(s.rpo_hours)}</TableCell>
                                    <TableCell className="hidden text-sm md:table-cell">{s.level ? `${s.level.measure} ${s.level.threshold}` : '—'}</TableCell>
                                    <TableCell className="hidden text-sm lg:table-cell">{s.sites.map((x) => x.name).join(', ') || '—'}</TableCell>
                                </TableRow>
                            );
                        })}</TableBody>
                    </Table></div>
                )}
            </QueryState>
            {(open === 'new' || current) && (
                <ServiceDialog key={open} org={org} manager={manager} meta={meta} settings={settings} service={current} onClose={() => setOpen('')} />
            )}
        </div>
    );
}

function ServiceDialog({ org, manager, meta, settings, service: s, onClose }: {
    org: number; manager: boolean; meta: TabProps['meta']; settings: Settings; service?: Service; onClose: () => void;
}) {
    const { t } = useTranslation();
    const tx = useText();
    const [f, setF] = useState<ServiceInput>({
        name: s?.name ?? '', description: s?.description ?? '', macro_area: s?.macro_area ?? '', category: s?.category ?? '', category_reason: s?.category_reason ?? '',
        rto_hours: s?.rto_hours ?? null, rpo_hours: s?.rpo_hours ?? null, level_name: s?.level_name ?? '', note: s?.note ?? '', site_ids: (s?.sites ?? []).map((x) => x.id),
    });
    const [level, setLevel] = useState({ measure: '', threshold: '' });
    const [confirming, setConfirming] = useState(false);
    const set = <K extends keyof ServiceInput>(k: K, v: ServiceInput[K]) => setF((x) => ({ ...x, [k]: v }));
    const num = (v: string) => (v === '' ? null : Number(v));
    const pre = settings.acn_model ? meta.catalog.macro_areas.find((m) => m.key === f.macro_area)?.categories[String(settings.acn_model)] : undefined;
    const catName = (c?: string) => tx(meta.catalog.categories.find((x) => x.key === c)?.title);
    const adding = f.level_name === NEW_LEVEL;
    const save = useWrite(() => nis2RegistersApi.saveService(org, adding ? { ...f, level_name: '', new_level: level } : f, s?.id), onClose);
    const remove = useWrite(() => nis2RegistersApi.removeService(org, s?.id ?? 0), onClose);
    const levels = settings.service_levels.filter((x) => x.kind === 'service');
    return (
        <RecordDialog wide title={s ? s.name : t('nis2reg.srv.new')} description={t('nis2reg.srv.dialog_help')} manager={manager} pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}
            actions={s && <Button type="button" variant="ghost" className="mr-auto" onClick={() => setConfirming(true)}>{t('common.delete')}</Button>}>
            <Field label={t('nis2reg.srv.name')}>{(i) => <Input id={i} required value={f.name} onChange={(e) => set('name', e.target.value)} />}</Field>
            <Field label={t('nis2reg.description')}>{(i) => <Textarea id={i} rows={2} value={f.description} onChange={(e) => set('description', e.target.value)} />}</Field>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.srv.macro')}>{(i) => <NativeSelect id={i} className={SELECT} required value={f.macro_area} onChange={(e) => set('macro_area', e.target.value)}>
                    <option value="">{t('nis2reg.srv.pick')}</option>{meta.catalog.macro_areas.map((m) => <option key={m.key} value={m.key}>{tx(m.title)}</option>)}</NativeSelect>}</Field>
                <Field label={t('nis2reg.srv.category')} help={pre ? t('nis2reg.srv.preassigned', { category: catName(pre) }) : settings.acn_model ? undefined : t('nis2reg.srv.no_model')}>{(i) => (
                    <NativeSelect id={i} className={SELECT} value={f.category} onChange={(e) => set('category', e.target.value as Category | '')}>
                        <option value="">{pre ? t('nis2reg.srv.use_preassigned', { category: catName(pre) }) : t('nis2reg.srv.pick')}</option>
                        {meta.catalog.categories.map((c) => <option key={c.key} value={c.key}>{tx(c.title)}</option>)}
                    </NativeSelect>)}</Field>
            </div>
            {f.category && f.category !== pre && <Field label={t('nis2reg.srv.reason')} help={pre ? t('nis2reg.srv.reason_help') : undefined}>{(i) => <Textarea id={i} required={!!pre} rows={2} value={f.category_reason} onChange={(e) => set('category_reason', e.target.value)} />}</Field>}
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.srv.rto')} help={t('nis2reg.srv.rto_help')}>{(i) => <Input id={i} type="number" min={0} step="any" value={f.rto_hours ?? ''} onChange={(e) => set('rto_hours', num(e.target.value))} />}</Field>
                <Field label={t('nis2reg.srv.rpo')} help={t('nis2reg.srv.rpo_help')}>{(i) => <Input id={i} type="number" min={0} step="any" value={f.rpo_hours ?? ''} onChange={(e) => set('rpo_hours', num(e.target.value))} />}</Field>
            </div>
            <Field label={t('nis2reg.srv.level')} help={<>{t('nis2reg.srv.level_help')} {meta.incidents_on && <Link to="/settings/modules/nis2" className="underline">{t('nis2reg.srv.level_link')}</Link>}</>}>{(i) => (
                <NativeSelect id={i} className={SELECT} value={f.level_name} onChange={(e) => set('level_name', e.target.value)}>
                    <option value="">{t('nis2reg.srv.no_level')}</option>
                    {f.level_name && !adding && !levels.some((x) => x.name === f.level_name) && <option value={f.level_name}>{f.level_name}</option>}
                    {levels.map((x) => <option key={x.name} value={x.name}>{x.name}: {x.measure} {x.threshold}</option>)}
                    <option value={NEW_LEVEL}>{t('nis2reg.srv.new_level')}</option>
                </NativeSelect>)}</Field>
            {adding && <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.srv.measure')}>{(i) => <Input id={i} required value={level.measure} placeholder={t('nis2reg.srv.measure_example')} onChange={(e) => setLevel({ ...level, measure: e.target.value })} />}</Field>
                <Field label={t('nis2reg.srv.threshold')}>{(i) => <Input id={i} required value={level.threshold} placeholder={t('nis2reg.srv.threshold_example')} onChange={(e) => setLevel({ ...level, threshold: e.target.value })} />}</Field>
            </div>}
            {meta.sites.length > 0 && <fieldset><legend className="text-sm font-medium">{t('nis2reg.srv.sites')}</legend>
                <div className="grid max-h-40 grid-cols-1 overflow-y-auto sm:grid-cols-2">{meta.sites.map((x) => (
                    <Check key={x.id} label={x.name} checked={f.site_ids.includes(x.id)} onChange={(v) => set('site_ids', v ? [...f.site_ids, x.id] : f.site_ids.filter((y) => y !== x.id))} />
                ))}</div></fieldset>}
            <Field label={t('nis2reg.note')}>{(i) => <Textarea id={i} rows={2} value={f.note} onChange={(e) => set('note', e.target.value)} />}</Field>
            <ConfirmDialog open={confirming} destructive title={t('nis2reg.srv.delete')} onConfirm={() => remove.mutate()} onCancel={() => setConfirming(false)} />
        </RecordDialog>
    );
}
