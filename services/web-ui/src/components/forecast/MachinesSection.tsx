import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Factory, Plus } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { SearchInput } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { assetsApi, type Asset, type AssetInput, type AssetIssue, type ForecastOverviewTag } from '@/api/forecast';
import { areasApi } from '@/api/areas';
import { sitesApi } from '@/api/sites';
import { equipmentApi } from '@/api/equipment';
import { ForecastRiskList } from '@/components/forecast/ForecastRisks';
import { InfoTip, Section } from '@/components/verticals/kit';
import { HEALTH_TONE, gatewayText } from '@/lib/forecastUi';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { fieldErrors } from '@/api/customFields';

const NONE = 'none';

/**
 * Machines: the tags of one machine together, with a health from their
 * forecasts — 100 minus the worst problem among its parts. A running-state
 * tag, when set, makes the members' forecasts learn from running time only.
 */
export function MachinesSection({ tags }: { tags: ForecastOverviewTag[] }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const { selectedOrgId } = useNavigationStore();
    const { data: assets, isLoading, error, refetch } = useQuery({
        queryKey: ['forecast-assets', selectedOrgId],
        queryFn: () => assetsApi.list(),
        refetchInterval: 60_000,
    });
    const [open, setOpen] = useState<Asset | null>(null);
    const [editing, setEditing] = useState<Asset | 'new' | null>(null);
    const [busy, setBusy] = useState(false);

    // Worst first: what needs looking at comes first.
    const sorted = useMemo(() => [...(assets ?? [])].sort((a, b) =>
        (a.health.score ?? 101) - (b.health.score ?? 101) || a.name.localeCompare(b.name)), [assets]);

    const refresh = () => qc.invalidateQueries({ queryKey: ['forecast-assets'] });
    const fromGateways = async () => {
        setBusy(true);
        try {
            const r = await assetsApi.fromGateways();
            toast.success(t('forecast.machines_created', { count: r.created }));
            await refresh();
        } catch (e) { showApiError(e, t('forecast.failed')); } finally { setBusy(false); }
    };
    const actions = isAdmin() && (
        <div className="flex flex-wrap gap-2">
            <Button variant="outline" disabled={busy} onClick={() => void fromGateways()}>{t('forecast.machines_from_gateways')}</Button>
            <Button onClick={() => setEditing('new')}><Plus className="size-4" /> {t('forecast.machines_new')}</Button>
        </div>
    );

    return (
        <>
            <QueryState isLoading={isLoading} error={assets ? undefined : error} onRetry={() => void refetch()}>
                {sorted.length === 0
                    ? <EmptyState className="rounded-lg border bg-card" icon={Factory} title={t('forecast.machines_empty')} description={t('forecast.machines_empty_desc')} action={actions || undefined} />
                    : (
                        <Section title={t('forecast.tab_machines')} description={t('forecast.machines_intro')} actions={actions}>
                            <MachineTable rows={sorted} onOpen={setOpen} />
                        </Section>
                    )}
            </QueryState>

            <Dialog open={!!open} onOpenChange={o => { if (!o) setOpen(null); }}>
                {open && (
                    <DialogContent className="max-w-3xl">
                        <DialogHeader>
                            <DialogTitle>{open.name}</DialogTitle>
                            {open.description
                                ? <DialogDescription>{open.description}</DialogDescription>
                                : <DialogDescription className="sr-only">{t('forecast.machine_members', { count: open.members.length })}</DialogDescription>}
                        </DialogHeader>
                        <MachineDetail asset={open} />
                        <CustomFieldsCard entity="machine" id={open.id} onSaved={() => void refresh()} />
                        {isAdmin() && (
                            <DialogFooter className="sm:justify-between">
                                <Button variant="ghost" className="text-destructive" onClick={async () => {
                                    if (!(await confirmAction({ title: t('forecast.machine_delete_q', { name: open.name }), description: t('forecast.machine_delete_desc'), confirmLabel: t('forecast.machine_delete'), destructive: true }))) return;
                                    try { await assetsApi.remove(open.id); setOpen(null); await refresh(); } catch (e) { showApiError(e, t('forecast.failed')); }
                                }}>{t('forecast.machine_delete')}</Button>
                                <Button onClick={() => { setEditing(open); setOpen(null); }}>{t('forecast.machine_edit')}</Button>
                            </DialogFooter>
                        )}
                    </DialogContent>
                )}
            </Dialog>

            <Dialog open={!!editing} onOpenChange={o => { if (!o) setEditing(null); }}>
                {editing && (
                    <DialogContent className="max-w-2xl">
                        <MachineForm key={editing === 'new' ? 'new' : editing.id} asset={editing === 'new' ? null : editing} tags={tags}
                            lines={[...new Set((assets ?? []).map(a => a.line ?? '').filter(Boolean))].sort()}
                            onCancel={() => setEditing(null)}
                            onDone={async () => { setEditing(null); await refresh(); }} />
                    </DialogContent>
                )}
            </Dialog>
        </>
    );
}

const LEVEL_TEXT: Record<Asset['health']['level'], string> = {
    good: '', watch: 'text-status-warning', critical: 'text-status-critical', unknown: 'text-muted-foreground',
};

function IssueText({ issue }: { issue: AssetIssue }) {
    const { t } = useTranslation();
    return (
        <>
            <span className="font-medium">{issue.alias}</span>{': '}
            {issue.kind === 'risk' && issue.risk
                ? `${t(`forecast.limit_${issue.risk.type}`).toLowerCase()}, ${t(`forecast.risk_${issue.risk.likelihood}`).toLowerCase()}`
                : t('forecast.issue_anomaly', { outside: issue.outside, checked: issue.checked })}
        </>
    );
}

function Problems({ asset }: { asset: Asset }) {
    const { t } = useTranslation();
    const { issues, known } = asset.health;
    if (issues.length === 0) return <span className="text-muted-foreground">{known > 0 ? t('forecast.machine_no_issues') : t('forecast.machine_unknown')}</span>;
    return (
        <>
            <IssueText issue={issues[0]} />
            {issues.length > 1 && <span className="block text-xs text-muted-foreground">{t('forecast.issues_more', { count: issues.length - 1 })}</span>}
        </>
    );
}

function MachineTable({ rows, onOpen }: { rows: Asset[]; onOpen: (a: Asset) => void }) {
    const { t } = useTranslation();
    const facts = (a: Asset) => `${t('forecast.machine_members', { count: a.health.members })}, ${t('forecast.machine_known', { known: a.health.known })}`;
    return (
        <>
            <ul className="divide-y rounded-lg border bg-card sm:hidden">
                {rows.map(a => (
                    <li key={a.id}>
                        <button type="button" onClick={() => onOpen(a)} className="grid w-full gap-2 px-4 py-3 text-left text-sm active:bg-muted/60">
                            <span className="flex items-baseline justify-between gap-3">
                                <span className="min-w-0 break-words text-base font-medium">{a.name}</span>
                                <span className={cn('text-xl font-semibold', LEVEL_TEXT[a.health.level])}>{a.health.score ?? '–'}</span>
                            </span>
                            <RangeBar value={a.health.score} tone={HEALTH_TONE[a.health.level]} />
                            <span><Problems asset={a} /></span>
                            <span className="text-xs text-muted-foreground">{facts(a)}</span>
                        </button>
                    </li>
                ))}
            </ul>
            <Card className="overflow-hidden max-sm:hidden">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('forecast.col_machine')}</TableHead>
                            <TableHead className="text-right"><span className="inline-flex items-center gap-1">{t('forecast.col_health')}<InfoTip className="-my-2">{t('forecast.health_hint')}</InfoTip></span></TableHead>
                            <TableHead className="w-[18%]" aria-hidden />
                            <TableHead>{t('forecast.col_problem')}</TableHead>
                            <TableHead>{t('forecast.machine_state_field')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {rows.map(a => (
                            <TableRow key={a.id} className="cursor-pointer" onClick={() => onOpen(a)}>
                                <TableCell>
                                    <button type="button" className="text-left font-medium hover:underline" onClick={e => { e.stopPropagation(); onOpen(a); }}>{a.name}</button>
                                    <div className="text-xs text-muted-foreground">{facts(a)}</div>
                                </TableCell>
                                <TableCell className={cn('text-right text-lg font-semibold', LEVEL_TEXT[a.health.level])}>{a.health.score ?? '–'}</TableCell>
                                <TableCell><RangeBar value={a.health.score} tone={HEALTH_TONE[a.health.level]} /></TableCell>
                                <TableCell><Problems asset={a} /></TableCell>
                                <TableCell className="text-muted-foreground">{a.state_alias || '–'}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </Card>
        </>
    );
}

function MachineDetail({ asset }: { asset: Asset }) {
    const { t } = useTranslation();
    const h = asset.health;
    return (
        <div className="space-y-6">
            <div className="grid items-center gap-x-6 gap-y-2 rounded-lg border px-4 py-3 sm:grid-cols-[auto_minmax(0,1fr)]">
                <div>
                    <div className="flex items-center gap-1 text-sm text-muted-foreground">{t('forecast.col_health')}<InfoTip className="-my-2">{t('forecast.health_hint')}</InfoTip></div>
                    <div className={cn('flex items-baseline gap-2 text-3xl font-semibold', LEVEL_TEXT[h.level])}>
                        {h.score ?? '–'}<span className="text-sm font-medium">{t(`forecast.health_${h.level}`)}</span>
                    </div>
                </div>
                <RangeBar value={h.score} tone={HEALTH_TONE[h.level]} className="h-3" />
            </div>
            <DetailList columns={2}>
                <DetailItem label={t('forecast.machine_line')}>{asset.line}</DetailItem>
                <DetailItem label={t('forecast.machine_state_field')}>
                    {asset.state_alias && <span className="inline-flex items-center gap-1">{asset.state_alias}<InfoTip className="-my-2">{t('forecast.machine_state_hint', { alias: asset.state_alias })}</InfoTip></span>}
                </DetailItem>
            </DetailList>
            <section className="space-y-2">
                <h3 className="text-sm font-semibold">{t('forecast.machine_parts')}</h3>
                <ul className="divide-y rounded-lg border">
                    {asset.members.map(m => (
                        <li key={m.tag_id} className="grid gap-x-6 gap-y-1 px-4 py-2.5 text-sm sm:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)] sm:items-center">
                            <div className="min-w-0">
                                <div className="break-words font-medium">{m.alias}</div>
                                <div className="text-xs text-muted-foreground">{gatewayText(m.gateway_name)}</div>
                            </div>
                            <div className="min-w-0">
                                {(m.risks ?? []).length > 0
                                    ? <ForecastRiskList risks={m.risks ?? []} unit={m.unit} compact />
                                    : (m.anomaly?.outside ?? 0) > 0
                                        ? <StatusBadge tone="warning">{t('forecast.anomaly_badge')}</StatusBadge>
                                        : <span className="text-muted-foreground">{m.status === 'ok' ? t('forecast.machine_no_issues') : t(`forecast.no_forecast_${m.status}`)}</span>}
                            </div>
                        </li>
                    ))}
                </ul>
            </section>
        </div>
    );
}

// Equipment types offered when the organization has no equipment templates
// (the Edifici/BMS pack off): the usual words. Any other can be typed.
const COMMON_TYPES = ['press', 'robot', 'cnc', 'conveyor', 'pump', 'compressor', 'oven', 'packaging', 'ahu', 'boiler', 'chiller', 'meter'];

function MachineForm({ asset, tags, lines, onDone, onCancel }: {
    asset: Asset | null; tags: ForecastOverviewTag[]; lines: string[]; onDone: () => Promise<void>; onCancel: () => void;
}) {
    const { t, i18n } = useTranslation();
    // Where the machine is in the plant: an area of the organization, or
    // (for a new machine) the area of its first tag, which the namespace
    // sync pins the first time it sees it.
    const [areaId, setAreaId] = useState<string>(asset?.area_id ? String(asset.area_id) : NONE);
    const { data: areas } = useQuery({ queryKey: ['areas', 'all'], queryFn: () => areasApi.getAll() });
    const { data: sites } = useQuery({ queryKey: ['sites', 'all'], queryFn: () => sitesApi.getAll() });
    const { data: templates } = useQuery({
        queryKey: ['equipment-templates'],
        // Off for an organization without the equipment module (403): the
        // common words are offered instead.
        queryFn: () => equipmentApi.templates().catch(() => []),
        staleTime: 5 * 60_000,
    });
    const siteName = (id: number) => sites?.find(s => s.id === id)?.name ?? '';
    const typeOptions = useMemo(() => {
        const fromTemplates = (templates ?? []).map(tp => ({ value: tp.id, label: i18n.language.startsWith('it') ? tp.name : tp.name_en }));
        const seen = new Set(fromTemplates.map(o => o.value));
        return [...fromTemplates, ...COMMON_TYPES.filter(v => !seen.has(v)).map(v => ({ value: v, label: t(`forecast.type_${v}`) }))];
    }, [templates, i18n.language, t]);
    const [name, setName] = useState(asset?.name ?? '');
    const [description, setDescription] = useState(asset?.description ?? '');
    const [line, setLine] = useState(asset?.line ?? '');
    const [equipmentType, setEquipmentType] = useState(asset?.equipment_type ?? '');
    const [stateTag, setStateTag] = useState<string>(asset?.state_tag_id ? String(asset.state_tag_id) : NONE);
    const [members, setMembers] = useState<Set<number>>(() => new Set(asset?.members.map(m => m.tag_id) ?? []));
    const [query, setQuery] = useState('');
    const [busy, setBusy] = useState(false);
    // The machine's own fields (a press's clamping force, a serial number…).
    const cf = useCustomForm('machine', { initial: asset ? asset.custom ?? {} : null });

    const shown = useMemo(() => {
        const q = query.trim().toLowerCase();
        return tags.filter(tg => !q || tg.alias.toLowerCase().includes(q) || tg.gateway_name.toLowerCase().includes(q)
            || tg.area_name.toLowerCase().includes(q)).slice(0, 300);
    }, [tags, query]);
    const bools = useMemo(() => tags.filter(tg => tg.data_type === 'BOOL'), [tags]);
    const toggle = (id: number, on: boolean) => setMembers(m => { const n = new Set(m); if (on) n.add(id); else n.delete(id); return n; });

    const save = async () => {
        const input: AssetInput = {
            name: name.trim(), description: description.trim(),
            state_tag_id: stateTag === NONE ? null : Number(stateTag), tag_ids: [...members],
            line: line.trim(), equipment_type: equipmentType.trim(),
            ...(areaId !== NONE ? { area_id: Number(areaId) } : {}),
            custom: cf.payload(),
        };
        if (!cf.validate()) return;
        setBusy(true);
        try {
            if (asset) await assetsApi.update(asset.id, input); else await assetsApi.create(input);
            toast.success(t('forecast.machine_saved'));
            await onDone();
        } catch (e) {
            if (!Object.keys(fieldErrors(e)).length || !cf.serverErrors(e)) showApiError(e, t('forecast.failed'));
        } finally { setBusy(false); }
    };

    return (
        <>
            <DialogHeader>
                <DialogTitle>{asset ? t('forecast.machine_edit_title') : t('forecast.machines_new')}</DialogTitle>
                <DialogDescription>{t('forecast.machine_form_hint')}</DialogDescription>
            </DialogHeader>
            <div className="space-y-6">
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={t('common.name')} htmlFor="m-name">
                        <Input id="m-name" value={name} onChange={e => setName(e.target.value)} maxLength={120} />
                    </Field>
                    <Field label={t('forecast.machine_description')} htmlFor="m-desc" optional>
                        <Input id="m-desc" value={description} onChange={e => setDescription(e.target.value)} />
                    </Field>
                </div>

                <section className="space-y-3">
                    <h3 className="flex items-center gap-1 text-sm font-semibold">{t('forecast.machine_place')}<InfoTip className="-my-2">{t('forecast.machine_place_hint')}</InfoTip></h3>
                    <div className="grid gap-4 sm:grid-cols-3">
                        <Field label={t('forecast.machine_area')} htmlFor="m-area">
                            <Select value={areaId} onValueChange={setAreaId}>
                                <SelectTrigger id="m-area"><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    {!asset?.area_id && <SelectItem value={NONE}>{t('forecast.machine_area_auto')}</SelectItem>}
                                    {(areas ?? []).map(a => (
                                        <SelectItem key={a.id} value={String(a.id)}>
                                            {siteName(a.site_id) ? `${siteName(a.site_id)} / ${a.name}` : a.name}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        </Field>
                        <Field label={t('forecast.machine_line')} htmlFor="m-line" optional>
                            <Input id="m-line" list="m-line-options" value={line} onChange={e => setLine(e.target.value)} maxLength={120} />
                            <datalist id="m-line-options">
                                {lines.map(l => <option key={l} value={l} />)}
                            </datalist>
                        </Field>
                        <Field label={t('forecast.machine_type')} htmlFor="m-type" optional>
                            <Input id="m-type" list="m-type-options" value={equipmentType} onChange={e => setEquipmentType(e.target.value)} maxLength={120} placeholder={t('forecast.machine_type_hint')} />
                            <datalist id="m-type-options">
                                {typeOptions.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
                            </datalist>
                        </Field>
                    </div>
                </section>

                <section className="space-y-3">
                    <h3 className="text-sm font-semibold">{t('forecast.machine_tags', { count: members.size })}</h3>
                    <SearchInput value={query} onValueChange={setQuery} placeholder={t('forecast.search')} aria-label={t('forecast.search')} className="sm:w-full" />
                    <ul className="max-h-64 divide-y overflow-y-auto rounded-md border">
                        {shown.length === 0 && <li className="px-3 py-2 text-sm text-muted-foreground">{t('forecast.empty_filtered')}</li>}
                        {shown.map(tg => (
                            <li key={tg.tag_id}>
                                <label className="flex cursor-pointer items-center gap-3 px-3 py-2 text-sm hover:bg-muted/50">
                                    <Checkbox checked={members.has(tg.tag_id)} onCheckedChange={v => toggle(tg.tag_id, v === true)} />
                                    <span className="min-w-0 flex-1 sm:flex sm:items-baseline sm:gap-3">
                                        <span className="block truncate sm:flex-1">{tg.alias}</span>
                                        <span className="block truncate text-xs text-muted-foreground sm:max-w-[45%]">{gatewayText(tg.gateway_name)}</span>
                                    </span>
                                </label>
                            </li>
                        ))}
                    </ul>
                    <Field label={t('forecast.machine_state_field')} htmlFor="m-state" hint={t('forecast.machine_state_help')} className="sm:max-w-sm">
                        <Select value={stateTag} onValueChange={setStateTag}>
                            <SelectTrigger id="m-state"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value={NONE}>{t('forecast.machine_state_none')}</SelectItem>
                                {bools.map(tg => <SelectItem key={tg.tag_id} value={String(tg.tag_id)}>{tg.alias} ({gatewayText(tg.gateway_name)})</SelectItem>)}
                            </SelectContent>
                        </Select>
                    </Field>
                </section>
                {cf.has && <div className="border-t pt-4"><CustomFieldsForm {...cf.formProps} idPrefix="machine-cf" /></div>}
            </div>
            <DialogFooter>
                <Button variant="outline" onClick={onCancel}>{t('common.cancel')}</Button>
                <Button onClick={() => void save()} disabled={busy || !name.trim()}>{t('forecast.machine_save')}</Button>
            </DialogFooter>
        </>
    );
}
