import { useCallback, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { Calculator, GitBranch, Pencil, Plus, Search, Trash2 } from '@/components/icons';

import { calcApi, CalculatedTag, CalcRequest, CalcTrigger, DependencyGraph, formatMs, parseDuration } from '@/api/calc';
import { areasApi } from '@/api/areas';
import { sitesApi } from '@/api/sites';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { formatLiveValue } from '@/lib/format';
import { livePoll } from '@/lib/livePoll';
import { useAuthStore } from '@/stores/useAuthStore';
import { usePagination } from '@/hooks/useDataTable';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { Field } from '@/components/ui/field';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { Skeleton } from '@/components/ui/skeleton';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import i18n from '@/i18n';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { InfoTip } from '@/components/verticals/kit';
import { CalcBuilder } from '@/components/calc/ExpressionBuilder';
import { ExpressionEditor } from '@/components/calc/ExpressionEditor';
import { ExpressionView } from '@/components/calc/ExpressionView';
import { FormSection } from '@/components/calc/FormSection';
import { formatMoment, formatPeriod } from '@/components/calc/format';

interface Draft {
    alias: string;
    area_id: number | null;
    unit: string;
    decimals: string;
    expression: string;
    trigger: CalcTrigger;
    period: string;
    description: string;
    enabled: boolean;
    historize: boolean;
}

const emptyDraft: Draft = {
    alias: '', area_id: null, unit: '', decimals: '2', expression: '', trigger: 'on_change', period: '1m',
    description: '', enabled: true, historize: true,
};

/** The figure with its unit, and a word when it is not to be trusted. */
function CalcValue({ calc, className }: { calc: CalculatedTag; className?: string }) {
    const { t } = useTranslation();
    const v = calc.status.last_value;
    const bad = calc.status.last_quality !== null && calc.status.last_quality !== 0;
    return (
        <span className={className}>
            {v === null || v === undefined ? <span className="text-muted-foreground">–</span> : (
                <span className="whitespace-nowrap">
                    <span className="font-semibold">{formatLiveValue(v, Math.max(0, Math.min(10, calc.decimals)))}</span>
                    {calc.unit && <span className="ml-1 text-xs text-muted-foreground">{calc.unit}</span>}
                </span>
            )}
            {bad && <StatusBadge tone="warning" className="ml-2">{t('calcPage.quality_bad')}</StatusBadge>}
        </span>
    );
}

const place = (c: CalculatedTag) => [c.site_name, c.area_name].filter(Boolean).join(', ');

const CalculatedTagsPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const { data: list = [], isLoading, error: listError, refetch } = useQuery({
        queryKey: ['calculated-tags'],
        queryFn: calcApi.list,
        refetchInterval: livePoll(5000),
    });
    const { data: areas = [], isSuccess: areasRead } = useQuery({ queryKey: ['areas'], queryFn: () => areasApi.getAll() });
    const { data: sites = [] } = useQuery({ queryKey: ['sites'], queryFn: () => sitesApi.getAll() });
    const siteName = useMemo(() => new Map(sites.map((s) => [s.id, s.name])), [sites]);

    const [search, setSearch] = useState('');
    const [only, setOnly] = useState<'error' | 'off' | null>(null);
    const inError = (c: CalculatedTag) => c.enabled && !!c.status.last_error;
    const errors = list.filter(inError).length;
    const off = list.filter((c) => !c.enabled).length;
    const q = search.trim().toLowerCase();
    const shown = list.filter((c) => (only === null || (only === 'error' ? inError(c) : !c.enabled))
        && (!q || [c.alias, c.area_name, c.site_name, c.expression, c.description, `t${c.tag_id}`, ...c.inputs.map((i) => i.alias)]
            .some((x) => (x ?? '').toLowerCase().includes(q))));
    const pager = usePagination(shown, 50);

    const [open, setOpen] = useState(false);
    const [editing, setEditing] = useState<CalculatedTag | null>(null);
    const [draft, setDraft] = useState<Draft>(emptyDraft);
    const [exprOk, setExprOk] = useState(false);
    const [depsFor, setDepsFor] = useState<CalculatedTag | null>(null);
    // New tags open on the guided builder, saved ones on their expression.
    const [exprTab, setExprTab] = useState<'builder' | 'expression'>('builder');

    const set = <K extends keyof Draft>(k: K, v: Draft[K]) => setDraft((d) => ({ ...d, [k]: v }));

    const openCreate = () => {
        setEditing(null);
        setDraft({ ...emptyDraft, area_id: areas[0]?.id ?? null });
        setExprTab('builder');
        setOpen(true);
    };
    const openEdit = (c: CalculatedTag) => {
        setEditing(c);
        setDraft({
            alias: c.alias, area_id: c.area_id, unit: c.unit, decimals: String(c.decimals), expression: c.expression,
            trigger: c.trigger, period: c.trigger === 'periodic' ? formatMs(c.period_ms).replace(/ /g, '') : '1m',
            description: c.description, enabled: c.enabled, historize: c.historize,
        });
        setExprTab('expression');
        setOpen(true);
    };

    const periodMs = draft.trigger === 'periodic' ? parseDuration(draft.period) : 0;
    const periodValid = draft.trigger !== 'periodic' || (periodMs !== null && periodMs >= 500 && periodMs <= 86_400_000);
    const decimals = Number(draft.decimals);
    const decimalsValid = Number.isInteger(decimals) && decimals >= 0 && decimals <= 10;
    const missing = [
        draft.alias.trim() === '' && t('calcPage.alias'),
        draft.area_id === null && t('calcPage.area'),
        (draft.expression.trim() === '' || !exprOk) && t('calcPage.expression'),
        !decimalsValid && t('calcPage.decimals'),
        !periodValid && t('calcPage.period'),
    ].filter(Boolean);
    const valid = missing.length === 0;

    const editingId = editing?.tag_id;
    const test = useCallback((expr: string) => calcApi.test(expr, editingId), [editingId]);

    const save = useMutation({
        mutationFn: async () => {
            const body: CalcRequest = {
                alias: draft.alias.trim(), unit: draft.unit.trim(), decimals, expression: draft.expression,
                trigger: draft.trigger, period_ms: draft.trigger === 'periodic' ? periodMs ?? 0 : 0,
                description: draft.description, enabled: draft.enabled, historize: draft.historize,
                // Set on the page of what is stored: left out, the server would take it as 0.
                deadband: editing?.deadband,
            };
            if (editing) return calcApi.update(editing.tag_id, body);
            return calcApi.create({ ...body, area_id: draft.area_id ?? undefined });
        },
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['calculated-tags'] });
            qc.invalidateQueries({ queryKey: ['tags'] });
            showApiSuccess(t('calcPage.saved'));
            setOpen(false);
        },
        onError: (e) => showApiError(e, t('calcPage.save_failed')),
    });

    const remove = useMutation({
        mutationFn: (id: number) => calcApi.remove(id),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['calculated-tags'] });
            showApiSuccess(t('calcPage.deleted'));
        },
        onError: (e) => showApiError(e, t('calcPage.delete_failed')),
    });

    const { data: deps, error: depsError, refetch: refetchDeps } = useQuery({
        queryKey: ['calc-deps', depsFor?.tag_id],
        queryFn: () => calcApi.dependencies(depsFor?.tag_id),
        enabled: depsFor !== null,
    });

    const rowActions = (c: CalculatedTag): RowAction[] => [
        { id: 'deps', label: t('calcPage.dependencies'), icon: GitBranch, onSelect: () => setDepsFor(c) },
        ...(isAdmin ? [
            { id: 'edit', label: t('common.edit'), icon: Pencil, primary: true, onSelect: () => openEdit(c) },
            { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true,
                onSelect: async () => {
                    if (await confirmAction({ title: i18n.t('ask.delete_named', { name: c.alias }), destructive: true })) {
                        remove.mutate(c.tag_id);
                    }
                } },
        ] : []),
    ];
    const pace = (c: CalculatedTag) => c.trigger === 'periodic' ? t('calcPage.every', { period: formatPeriod(c.period_ms) }) : t('calcPage.on_change');
    const stateOf = (c: CalculatedTag) => !c.enabled ? <StatusBadge tone="neutral">{t('calcPage.disabled')}</StatusBadge>
        : c.status.last_error ? <StatusBadge tone="critical">{t('calcPage.in_error')}</StatusBadge> : null;

    const noArea = areasRead && areas.length === 0;

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('calcPage.title')}
                description={t('calcPage.subtitle')}
                actions={isAdmin && (
                    <Button onClick={openCreate} disabled={areas.length === 0} data-testid="calc-new"
                        title={areas.length === 0 ? t('coreTables.calc.need_area') : undefined}>
                        <Plus size={16} aria-hidden /> {t('calcPage.new')}
                    </Button>
                )}
            />

            {isLoading ? <PageSkeleton /> : listError ? (
                <ErrorState title={t('coreTables.calc.load_error')} error={listError} onRetry={() => void refetch()} />
            ) : list.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={Calculator} title={t('coreTables.calc.empty_title')} description={t(noArea ? 'coreTables.calc.need_area' : 'coreTables.calc.empty_desc')}
                        action={!isAdmin ? undefined : noArea ? (
                            <Button variant="outline" asChild><Link to="/areas">{t('empty.go_areas')}</Link></Button>
                        ) : areas.length > 0 ? (
                            <Button onClick={openCreate}>{t('coreTables.calc.empty_cta')}</Button>
                        ) : undefined} />
                </div>
            ) : (
                <div className="space-y-3">
                    <Toolbar>
                        <SearchInput value={search} onValueChange={setSearch} placeholder={t('calcPage.search_list')} className="sm:w-80" />
                        {(errors > 0 || only === 'error') && (
                            <FilterChip pressed={only === 'error'} onPressedChange={(v) => setOnly(v ? 'error' : null)} count={errors}>{t('calcPage.filter_error')}</FilterChip>
                        )}
                        {(off > 0 || only === 'off') && (
                            <FilterChip pressed={only === 'off'} onPressedChange={(v) => setOnly(v ? 'off' : null)} count={off}>{t('calcPage.filter_off')}</FilterChip>
                        )}
                    </Toolbar>
                    <div className="overflow-hidden rounded-lg border bg-card">
                        {shown.length === 0 ? (
                            <EmptyState icon={Search} title={t('empty.no_match')}
                                action={<Button variant="outline" onClick={() => { setSearch(''); setOnly(null); }}>{t('calcPage.show_all')}</Button>} />
                        ) : (
                            <>
                                <div className="max-md:hidden">
                                    <Table>
                                        <TableHeader>
                                            <TableRow>
                                                <TableHead>{t('calcPage.alias')}</TableHead>
                                                <TableHead className="text-right">{t('calcPage.last_value')}</TableHead>
                                                <TableHead>{t('calcPage.expression')}</TableHead>
                                                <TableHead>{t('calcPage.trigger')}</TableHead>
                                                <TableHead className="max-xl:hidden">{t('calcPage.last_eval')}</TableHead>
                                                <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                            </TableRow>
                                        </TableHeader>
                                        <TableBody>
                                            {pager.visible.map((c) => (
                                                <TableRow key={c.tag_id}>
                                                    <TableCell>
                                                        <div className="flex flex-wrap items-center gap-x-2">
                                                            <span className="font-medium">{c.alias}</span>
                                                            <span className="font-mono text-xs text-muted-foreground">t{c.tag_id}</span>
                                                            {stateOf(c)}
                                                        </div>
                                                        <div className="text-xs text-muted-foreground">{place(c)}</div>
                                                    </TableCell>
                                                    <TableCell className="text-right"><CalcValue calc={c} /></TableCell>
                                                    <TableCell className="max-w-md">
                                                        <ExpressionView expression={c.expression} inputs={c.inputs} className="line-clamp-3" />
                                                        {c.status.last_error && <p className="mt-0.5 text-xs text-status-critical">{c.status.last_error}</p>}
                                                    </TableCell>
                                                    <TableCell className="xl:whitespace-nowrap">
                                                        {pace(c)}
                                                        {c.status.last_eval_at && <span className="block text-xs text-muted-foreground xl:hidden">{t('calcPage.last_eval')}: {formatMoment(c.status.last_eval_at)}</span>}
                                                    </TableCell>
                                                    <TableCell className="whitespace-nowrap text-muted-foreground max-xl:hidden">{formatMoment(c.status.last_eval_at)}</TableCell>
                                                    <TableCell><RowActions label={c.alias} actions={rowActions(c)} /></TableCell>
                                                </TableRow>
                                            ))}
                                        </TableBody>
                                    </Table>
                                </div>
                                <ul className="divide-y md:hidden">
                                    {pager.visible.map((c) => (
                                        <li key={c.tag_id} className="space-y-1.5 px-4 py-3">
                                            <div className="flex items-baseline justify-between gap-3">
                                                <span className="min-w-0">
                                                    <span className="font-medium">{c.alias}</span>{' '}
                                                    <span className="font-mono text-xs text-muted-foreground">t{c.tag_id}</span>
                                                </span>
                                                <CalcValue calc={c} className="shrink-0 text-base" />
                                            </div>
                                            <ExpressionView expression={c.expression} inputs={c.inputs} className="line-clamp-3" />
                                            {c.status.last_error && <p className="text-xs text-status-critical">{c.status.last_error}</p>}
                                            <div className="flex items-center justify-between gap-3">
                                                <div className="min-w-0 text-xs text-muted-foreground">
                                                    <p>{place(c)}</p>
                                                    {c.enabled ? <p>{pace(c)}</p> : stateOf(c)}
                                                    {c.status.last_eval_at && <p>{t('calcPage.last_eval')}: {formatMoment(c.status.last_eval_at)}</p>}
                                                </div>
                                                <RowActions label={c.alias} actions={rowActions(c)} className="shrink-0" />
                                            </div>
                                        </li>
                                    ))}
                                </ul>
                            </>
                        )}
                    </div>
                    <DataTablePagination {...pager} />
                </div>
            )}

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-w-3xl">
                    <DialogHeader>
                        <DialogTitle>{editing ? t('calcPage.edit_title') : t('calcPage.new_title')}</DialogTitle>
                        <DialogDescription>{t('calcPage.dialog_desc')}</DialogDescription>
                    </DialogHeader>
                    <div className="space-y-5">
                        <FormSection>
                            <div className="grid gap-3 sm:grid-cols-2">
                                <Field label={t('calcPage.alias')} htmlFor="calc-alias" hint={t('coreTables.calc.alias_hint')}>
                                    <Input id="calc-alias" value={draft.alias} onChange={(e) => set('alias', e.target.value)} placeholder="energia_linea_1" />
                                </Field>
                                <Field label={t('calcPage.area')} htmlFor="calc-area">
                                    <Select value={draft.area_id ? String(draft.area_id) : ''} disabled={editing !== null}
                                        onValueChange={(v) => set('area_id', Number(v))}>
                                        <SelectTrigger id="calc-area"><SelectValue placeholder={t('calcPage.choose_area')} /></SelectTrigger>
                                        <SelectContent>
                                            {areas.map((a) => (
                                                <SelectItem key={a.id} value={String(a.id)}>
                                                    {[siteName.get(a.site_id), a.name].filter(Boolean).join(', ')}
                                                </SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                </Field>
                            </div>
                        </FormSection>
                        <FormSection title={t('calcPage.section_formula')}>
                            <Tabs value={exprTab} onValueChange={(v) => setExprTab(v as 'builder' | 'expression')}>
                                <TabsList>
                                    <TabsTrigger value="builder" data-testid="builder-tab">{t('exprBuilder.tab_builder')}</TabsTrigger>
                                    <TabsTrigger value="expression">{t('exprBuilder.tab_expression')}</TabsTrigger>
                                </TabsList>
                                <TabsContent value="builder">
                                    <CalcBuilder test={test} excludeTagId={editing?.tag_id} onApply={(r) => {
                                        setDraft((d) => ({
                                            ...d, expression: r.expression, trigger: r.trigger, period: r.period ?? d.period,
                                            unit: d.unit || r.unit || '',
                                        }));
                                        setExprTab('expression');
                                    }} />
                                </TabsContent>
                                <TabsContent value="expression">
                                    <Field htmlFor="calc-expr" label={t('calcPage.expression')}
                                        action={<InfoTip label={t('calcPage.expression_help_title')} className="-my-1.5 self-center">{t('calcPage.expression_help')}</InfoTip>}>
                                        <ExpressionEditor id="calc-expr" value={draft.expression} onChange={(v) => set('expression', v)}
                                            test={test} excludeTagId={editing?.tag_id} onResult={setExprOk} scope={`calc-${editing?.tag_id ?? 0}`}
                                            placeholder='integral(potenza, "15m")' />
                                    </Field>
                                </TabsContent>
                            </Tabs>
                        </FormSection>
                        <FormSection title={t('calcPage.section_result')}>
                            <div className="grid grid-cols-2 gap-3 sm:grid-cols-[7rem_7rem_minmax(0,1fr)_7rem]">
                                <Field label={t('calcPage.unit')} htmlFor="calc-unit">
                                    <Input id="calc-unit" value={draft.unit} onChange={(e) => set('unit', e.target.value)} placeholder="kWh" />
                                </Field>
                                <Field label={t('calcPage.decimals')} htmlFor="calc-dec">
                                    <Input id="calc-dec" type="number" min={0} max={10} value={draft.decimals} aria-invalid={!decimalsValid}
                                        onChange={(e) => set('decimals', e.target.value)} />
                                </Field>
                                <Field label={t('calcPage.trigger')} htmlFor="calc-trigger" className="max-sm:col-span-2"
                                    action={<InfoTip label={t('calcPage.trigger')} className="-my-1.5 self-center">{t('coreTables.calc.trigger_hint')}</InfoTip>}>
                                    <Select value={draft.trigger} onValueChange={(v) => set('trigger', v as CalcTrigger)}>
                                        <SelectTrigger id="calc-trigger"><SelectValue /></SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value="on_change">{t('calcPage.on_change')}</SelectItem>
                                            <SelectItem value="periodic">{t('calcPage.periodic')}</SelectItem>
                                        </SelectContent>
                                    </Select>
                                </Field>
                                {draft.trigger === 'periodic' && (
                                    <Field label={t('calcPage.period')} htmlFor="calc-period">
                                        <Input id="calc-period" value={draft.period} onChange={(e) => set('period', e.target.value)}
                                            placeholder="15m" aria-invalid={!periodValid} />
                                    </Field>
                                )}
                            </div>
                            <Field label={t('calcPage.description')} optional htmlFor="calc-desc">
                                <Input id="calc-desc" value={draft.description} onChange={(e) => set('description', e.target.value)} />
                            </Field>
                            <div className="flex flex-wrap gap-x-8 gap-y-3 pt-1">
                                <label className="flex items-center gap-2 text-sm">
                                    <Switch checked={draft.enabled} onCheckedChange={(v) => set('enabled', v)} /> {t('calcPage.enabled')}
                                </label>
                                <label className="flex items-center gap-2 text-sm">
                                    <Switch checked={draft.historize} onCheckedChange={(v) => set('historize', v)} /> {t('calcPage.historize')}
                                </label>
                            </div>
                        </FormSection>
                    </div>
                    <DialogFooter>
                        {!valid && <p className="text-sm text-muted-foreground max-sm:order-last sm:mr-auto sm:self-center">{t('calcPage.missing', { what: missing.join(', ') })}</p>}
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={() => save.mutate()} disabled={!valid || save.isPending}>
                            {save.isPending ? t('calcPage.saving') : editing ? t('common.save') : t('common.create')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={depsFor !== null} onOpenChange={(o) => !o && setDepsFor(null)}>
                <DialogContent className="max-w-lg">
                    <DialogHeader>
                        <DialogTitle>{t('calcPage.dependencies_of', { name: depsFor?.alias ?? '' })}</DialogTitle>
                        <DialogDescription>{t('calcPage.dependencies_desc')}</DialogDescription>
                    </DialogHeader>
                    {depsFor && <ExpressionView expression={depsFor.expression} inputs={depsFor.inputs} className="block rounded-md bg-muted px-3 py-2" />}
                    {depsFor && !deps && depsError && <ErrorState className="py-6" error={depsError} onRetry={() => void refetchDeps()} />}
                    {depsFor && !deps && !depsError && <div className="space-y-2" aria-busy="true"><Skeleton className="h-6 w-full" /><Skeleton className="h-6 w-2/3" /></div>}
                    {deps && depsFor && (
                        <div className="space-y-4">
                            <DependencyList title={t('calcPage.reads')} deps={deps} empty={t('calcPage.reads_none')}
                                ids={deps.edges.filter((e) => e.to === `t${depsFor.tag_id}`).map((e) => e.from)} />
                            <DependencyList title={t('calcPage.read_by')} deps={deps} empty={t('calcPage.read_by_none')}
                                ids={deps.edges.filter((e) => e.from === `t${depsFor.tag_id}`).map((e) => e.to)} />
                        </div>
                    )}
                </DialogContent>
            </Dialog>
        </div>
    );
};

const KIND_LABEL = { rule: 'calcPage.kind_rule', calculated: 'calcPage.kind_calc', tag: 'calcPage.kind_tag' } as const;

function DependencyList({ title, ids, deps, empty }: { title: string; ids: string[]; deps: DependencyGraph; empty: string }) {
    const { t } = useTranslation();
    return (
        <section>
            <h3 className="border-b pb-1 text-sm font-semibold">{title}</h3>
            {ids.length === 0 ? <p className="py-2 text-sm text-muted-foreground">{empty}</p> : (
                <ul className="divide-y">
                    {ids.map((id) => {
                        const n = deps.nodes.find((x) => x.id === id);
                        return (
                            <li key={id} className="flex items-baseline justify-between gap-3 py-1.5 text-sm">
                                <span className="min-w-0 font-medium">{n?.name || id}</span>
                                {n && <span className="shrink-0 text-xs text-muted-foreground">{t(KIND_LABEL[n.kind])}</span>}
                            </li>
                        );
                    })}
                </ul>
            )}
        </section>
    );
}

export default CalculatedTagsPage;
