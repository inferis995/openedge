import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Boxes, Plus } from '@/components/icons';
import { nis2RegistersApi, type Category, type Service, type ServiceInput, type Settings } from '@/api/nis2Registers';
import { Button } from '@/components/ui/button';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { MoreActions } from '@/components/ui/more-actions';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { InfoTip } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { download } from '@/lib/otAssets';
import { DeleteButton, Field, FieldGroup, None, PickList, RecordDialog, Refs, Register, RowTitle } from './common';
import { inOrder, useAskDelete, useLang, useText, useWrite, type TabProps } from './shared';

const RANK: Record<Category, number> = { high: 1, medium: 2, low: 3, minimal: 4 };
const NEW_LEVEL = '__new__';

/** Servizi e attività: the entity's activities by ACN macro-area, with how much an interruption matters. */
export function ServicesTab({ org, manager, meta, open, setOpen, settings }: TabProps & { settings: Settings }) {
    const { t, i18n } = useTranslation();
    const lang = useLang();
    const tx = useText();
    const [cat, setCat] = useState('');
    const [q, setQ] = useState('');
    const list = useQuery({ queryKey: ['nis2reg', 'services', org], queryFn: () => nis2RegistersApi.services(org) });
    const catName = (c: string) => tx(meta.catalog.categories.find((x) => x.key === c)?.title);
    const needle = q.toLowerCase();
    const all = list.data ?? [];
    const current = all.find((x) => String(x.id) === open);
    // Without a category first, then what stops the company the most.
    const rows = inOrder(all.filter((s) => (!cat || (s.category || s.preassigned) === cat) && (!needle || `${s.name} ${s.description}`.toLowerCase().includes(needle))),
        (s) => RANK[(s.category || s.preassigned) as Category] ?? 0, () => '', (s) => s.name);
    const get = async (columns: 'acn' | 'full') => {
        try { download(await nis2RegistersApi.exportServices(org, columns, lang), 'nis2-services.csv'); } catch (e) { showApiError(e, t('nis2reg.download_failed')); }
    };
    const nf = new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 2 });
    const hours = (n: number | null) => (n === null ? <None /> : <span>{nf.format(n)} <span className="text-muted-foreground">h</span></span>);
    return (
        <div className="space-y-3">
            <Toolbar>
                <SearchInput value={q} onValueChange={setQ} placeholder={t('nis2reg.srv.search')} />
                <NativeSelect aria-label={t('nis2reg.srv.category')} className="max-sm:w-full" value={cat} onChange={(e) => setCat(e.target.value)}>
                    <option value="">{t('nis2reg.srv.all_categories')}</option>
                    {meta.catalog.categories.map((c) => <option key={c.key} value={c.key}>{tx(c.title)}</option>)}
                </NativeSelect>
                <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
                    <MoreActions label={t('nis2reg.export')} actions={[
                        { id: 'acn', label: t('nis2reg.srv.export_acn'), onSelect: () => void get('acn') },
                        { id: 'full', label: t('nis2reg.export_full'), onSelect: () => void get('full') },
                    ]} />
                    {manager && <Button onClick={() => setOpen('new')}><Plus className="size-4" aria-hidden />{t('nis2reg.srv.new')}</Button>}
                </div>
            </Toolbar>
            <p className="text-sm text-muted-foreground">{t('nis2reg.srv.intro')} <InfoTip label={t('nis2reg.srv.source')} className="-my-1 align-middle"><Refs refs={[meta.catalog.macro_ref]} catalog={meta.catalog} /></InfoTip></p>
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                <Register icon={Boxes} empty={rows.length === 0} filtered={!!needle || !!cat} onClear={() => { setQ(''); setCat(''); }}
                    title={t('nis2reg.srv.empty')} help={t('nis2reg.srv.empty_help')}>
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2reg.srv.one')}</TableHead><TableHead>{t('nis2reg.srv.category')}</TableHead><TableHead>{t('nis2reg.srv.macro')}</TableHead>
                            <TableHead className="hidden text-right md:table-cell">{t('nis2reg.srv.rto_short')}</TableHead><TableHead className="hidden text-right md:table-cell">{t('nis2reg.srv.rpo_short')}</TableHead>
                            <TableHead className="hidden lg:table-cell">{t('nis2reg.srv.level')}</TableHead><TableHead className="hidden xl:table-cell">{t('nis2reg.srv.sites')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((s) => {
                            const c = s.category || s.preassigned;
                            return (
                                <TableRow key={s.id} className="cursor-pointer" onClick={() => setOpen(s.id)}>
                                    <TableCell className="sm:min-w-56"><RowTitle onOpen={() => setOpen(s.id)} sub={s.description}>{s.name}</RowTitle></TableCell>
                                    <TableCell className="sm:whitespace-nowrap"><div>{c ? <span className={c === 'high' ? 'font-medium' : undefined}>{catName(c)}</span> : <StatusBadge tone="warning" dot={false}>{t('nis2reg.srv.to_pick')}</StatusBadge>}
                                        {s.category && s.preassigned && s.category !== s.preassigned && <div className="text-xs text-muted-foreground">{t('nis2reg.srv.changed_from', { category: catName(s.preassigned) })}</div>}</div></TableCell>
                                    <TableCell>{tx(meta.catalog.macro_areas.find((m) => m.key === s.macro_area)?.title) || <None />}</TableCell>
                                    <TableCell className="hidden whitespace-nowrap text-right md:table-cell">{hours(s.rto_hours)}</TableCell>
                                    <TableCell className="hidden whitespace-nowrap text-right md:table-cell">{hours(s.rpo_hours)}</TableCell>
                                    <TableCell className="hidden lg:table-cell">{s.level ? <div>{s.level.measure}<div className="text-xs text-muted-foreground">{s.level.threshold}</div></div> : <None />}</TableCell>
                                    <TableCell className="hidden xl:table-cell">{s.sites.map((x) => x.name).join(', ') || <None />}</TableCell>
                                </TableRow>
                            );
                        })}</TableBody>
                    </Table>
                </Register>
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
    const askDelete = useAskDelete();
    const [f, setF] = useState<ServiceInput>({
        name: s?.name ?? '', description: s?.description ?? '', macro_area: s?.macro_area ?? '', category: s?.category ?? '', category_reason: s?.category_reason ?? '',
        rto_hours: s?.rto_hours ?? null, rpo_hours: s?.rpo_hours ?? null, level_name: s?.level_name ?? '', note: s?.note ?? '', site_ids: (s?.sites ?? []).map((x) => x.id),
    });
    const [level, setLevel] = useState({ measure: '', threshold: '' });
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
            actions={s && <DeleteButton onClick={() => void askDelete(t('nis2reg.delete_ask', { name: s.name }), () => remove.mutate())} />}>
            <FieldGroup>
                <Field wide label={t('nis2reg.srv.name')}>{(i) => <Input id={i} required value={f.name} onChange={(e) => set('name', e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.description')}>{(i) => <Textarea id={i} rows={2} value={f.description} onChange={(e) => set('description', e.target.value)} />}</Field>
            </FieldGroup>
            <FieldGroup title={t('nis2reg.srv.categorisation')}>
                <Field label={t('nis2reg.srv.macro')}>{(i) => <NativeSelect id={i} className="w-full" required value={f.macro_area} onChange={(e) => set('macro_area', e.target.value)}>
                    <option value="">{t('nis2reg.srv.pick')}</option>{meta.catalog.macro_areas.map((m) => <option key={m.key} value={m.key}>{tx(m.title)}</option>)}</NativeSelect>}</Field>
                <Field label={t('nis2reg.srv.category')} help={pre ? t('nis2reg.srv.preassigned', { category: catName(pre) }) : settings.acn_model ? undefined : t('nis2reg.srv.no_model')}>{(i) => (
                    <NativeSelect id={i} className="w-full" value={f.category} onChange={(e) => set('category', e.target.value as Category | '')}>
                        <option value="">{pre ? t('nis2reg.srv.use_preassigned', { category: catName(pre) }) : t('nis2reg.srv.pick')}</option>
                        {meta.catalog.categories.map((c) => <option key={c.key} value={c.key}>{tx(c.title)}</option>)}
                    </NativeSelect>)}</Field>
                {f.category && f.category !== pre && <Field wide label={t('nis2reg.srv.reason')} help={pre ? t('nis2reg.srv.reason_help') : undefined}>{(i) => <Textarea id={i} required={!!pre} rows={2} value={f.category_reason} onChange={(e) => set('category_reason', e.target.value)} />}</Field>}
            </FieldGroup>
            <FieldGroup title={t('nis2reg.srv.recovery')}>
                <Field label={t('nis2reg.srv.rto')} help={t('nis2reg.srv.rto_help')}>{(i) => <Input id={i} type="number" className="sm:w-32" min={0} step="any" value={f.rto_hours ?? ''} onChange={(e) => set('rto_hours', num(e.target.value))} />}</Field>
                <Field label={t('nis2reg.srv.rpo')} help={t('nis2reg.srv.rpo_help')}>{(i) => <Input id={i} type="number" className="sm:w-32" min={0} step="any" value={f.rpo_hours ?? ''} onChange={(e) => set('rpo_hours', num(e.target.value))} />}</Field>
                <Field wide label={t('nis2reg.srv.level')} help={<>{t('nis2reg.srv.level_help')} {meta.incidents_on && <Link to="/settings/modules/nis2" className="underline underline-offset-2">{t('nis2reg.srv.level_link')}</Link>}</>}>{(i) => (
                    <NativeSelect id={i} className="w-full" value={f.level_name} onChange={(e) => set('level_name', e.target.value)}>
                        <option value="">{t('nis2reg.srv.no_level')}</option>
                        {f.level_name && !adding && !levels.some((x) => x.name === f.level_name) && <option value={f.level_name}>{f.level_name}</option>}
                        {levels.map((x) => <option key={x.name} value={x.name}>{x.name}: {x.measure} {x.threshold}</option>)}
                        <option value={NEW_LEVEL}>{t('nis2reg.srv.new_level')}</option>
                    </NativeSelect>)}</Field>
                {adding && <>
                    <Field label={t('nis2reg.srv.measure')}>{(i) => <Input id={i} required value={level.measure} placeholder={t('nis2reg.srv.measure_example')} onChange={(e) => setLevel({ ...level, measure: e.target.value })} />}</Field>
                    <Field label={t('nis2reg.srv.threshold')}>{(i) => <Input id={i} required value={level.threshold} placeholder={t('nis2reg.srv.threshold_example')} onChange={(e) => setLevel({ ...level, threshold: e.target.value })} />}</Field>
                </>}
            </FieldGroup>
            <FieldGroup>
                {meta.sites.length > 0 && <PickList label={t('nis2reg.srv.sites')} options={meta.sites} value={f.site_ids} onChange={(v) => set('site_ids', v)} />}
                <Field wide label={t('nis2reg.note')}>{(i) => <Textarea id={i} rows={2} value={f.note} onChange={(e) => set('note', e.target.value)} />}</Field>
            </FieldGroup>
        </RecordDialog>
    );
}
