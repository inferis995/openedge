import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, CheckCircle2, FileDown, FlaskConical, Link2, MessageSquarePlus, Package, Plus, Search, ShieldCheck, ShieldX } from '@/components/icons';

import { batchApi, type Batch, type BatchState, type PhaseRun, type Version } from '@/api/batch';
import { mesApi } from '@/api/mes';
import { useCan } from '@/components/batch/useCan';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { ACTIVE, FINAL } from '@/lib/batch';
import { fmtNum, fmtTime } from '@/lib/mesFormat';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { Field, Progress } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { BatchStateBadge, CommandBar, ConfirmDialog, ProcedureView } from '@/components/batch/BatchParts';
import { cn } from '@/lib/utils';

const FILTERS: { key: string; states: string }[] = [
    { key: 'active', states: ACTIVE.join(',') },
    { key: 'idle', states: 'idle' },
    { key: 'ended', states: FINAL.join(',') },
    { key: 'all', states: '' },
];

const BatchesPage = () => {
    const { id } = useParams();
    return id ? <BatchDetail id={Number(id)} /> : <BatchList />;
};

function BatchList() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [filter, setFilter] = useState('all');
    const [q, setQ] = useState('');
    const [open, setOpen] = useState(false);
    const states = FILTERS.find((f) => f.key === filter)?.states ?? '';
    const { data = [], isLoading, error, refetch } = useQuery({
        queryKey: ['batches', states, q],
        queryFn: () => batchApi.batches({ status: states || undefined, q: q || undefined }),
        refetchInterval: 5_000,
    });
    return (
        <div className="space-y-4">
            <PageHeader title={t('batch.title')} icon={FlaskConical} description={t('batch.description')}
                actions={<Button onClick={() => setOpen(true)}><Plus className="mr-2 size-4" />{t('batch.new')}</Button>}
                secondaryActions={<Button variant="outline" asChild><Link to="/batch-recipes">{t('batch.recipes.title')}</Link></Button>} />
            <div className="flex flex-wrap items-center gap-2">
                <div className="inline-flex rounded-lg bg-muted p-1" role="tablist">
                    {FILTERS.map((f) => (
                        <button key={f.key} type="button" role="tab" aria-selected={filter === f.key}
                            className={cn('rounded-md px-3 py-1.5 text-sm', filter === f.key ? 'bg-background font-medium ' : 'text-muted-foreground')}
                            onClick={() => setFilter(f.key)}>{t(`batch.filter.${f.key}`)}</button>
                    ))}
                </div>
                <div className="relative w-full sm:w-64">
                    <Search className="absolute left-2.5 top-2.5 size-4 text-muted-foreground" aria-hidden />
                    <Input className="pl-8" placeholder={t('batch.search')} value={q} onChange={(e) => setQ(e.target.value)} aria-label={t('batch.search')} />
                </div>
            </div>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')}>
                {data.length === 0 ? (
                    <EmptyState icon={FlaskConical} title={t('batch.empty')} description={t('batch.empty_hint')}
                        action={<Button onClick={() => setOpen(true)}><Plus className="mr-2 size-4" />{t('batch.new')}</Button>} />
                ) : (
                    <div className="overflow-x-auto rounded-lg border">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('batch.code')}</TableHead>
                                    <TableHead>{t('batch.recipe')}</TableHead>
                                    <TableHead>{t('batch.status')}</TableHead>
                                    <TableHead className="hidden md:table-cell">{t('batch.units')}</TableHead>
                                    <TableHead className="hidden sm:table-cell">{t('batch.size')}</TableHead>
                                    <TableHead className="min-w-32">{t('batch.progress')}</TableHead>
                                    <TableHead className="hidden lg:table-cell">{t('batch.started')}</TableHead>
                                    <TableHead>{t('batch.attention')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {data.map((b) => (
                                    <TableRow key={b.id} className="cursor-pointer" onClick={() => navigate(`/batches/${b.id}`)}>
                                        <TableCell className="font-medium"><Link to={`/batches/${b.id}`} onClick={(e) => e.stopPropagation()}>{b.code}</Link></TableCell>
                                        <TableCell>{b.recipe_code} <span className="text-muted-foreground">v{b.version}</span></TableCell>
                                        <TableCell><BatchStateBadge state={b.status} /></TableCell>
                                        <TableCell className="hidden md:table-cell">{Object.values(b.unit_names).join(', ')}</TableCell>
                                        <TableCell className="hidden tabular-nums sm:table-cell">{fmtNum(b.size, 3)} {b.uom}</TableCell>
                                        <TableCell><div className="flex items-center gap-2"><Progress value={b.progress} /><span className="w-10 text-right text-xs tabular-nums">{Math.round(b.progress)}%</span></div></TableCell>
                                        <TableCell className="hidden text-sm lg:table-cell">{fmtTime(b.started_at)}</TableCell>
                                        <TableCell>
                                            <div className="flex flex-wrap gap-1">
                                                {b.prompts > 0 && <ToneBadge tone="info" pulse>{t('batch.prompts', { count: b.prompts })}</ToneBadge>}
                                                {b.open_deviations > 0 && <ToneBadge tone="warning">{t('batch.deviations_open', { count: b.open_deviations })}</ToneBadge>}
                                                {b.released_at && <ToneBadge tone="good">{t('batch.released')}</ToneBadge>}
                                            </div>
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
            {open && <NewBatchDialog onClose={() => setOpen(false)} onCreated={(b) => navigate(`/batches/${b.id}`)} />}
        </div>
    );
}

/** A new batch: an approved recipe, its size, the unit of each unit
 * procedure, the formula within its limits, the order it makes. */
export function NewBatchDialog({ onClose, onCreated, recipeId }: { onClose: () => void; onCreated: (b: Batch) => void; recipeId?: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: recipes = [] } = useQuery({ queryKey: ['batch-recipes', ''], queryFn: () => batchApi.recipes() });
    const approved = recipes.filter((r) => r.approved);
    const [rid, setRid] = useState<number | ''>(recipeId ?? '');
    const recipe = approved.find((r) => r.id === rid);
    const { data: version } = useQuery({
        queryKey: ['batch-version', rid, recipe?.approved?.version],
        queryFn: () => batchApi.version(Number(rid), recipe?.approved?.version ?? 0),
        enabled: !!recipe?.approved,
    });
    const { data: classes = [] } = useQuery({ queryKey: ['batch-classes'], queryFn: batchApi.classes });
    const { data: orders = [] } = useQuery({ queryKey: ['mes-orders', 'for-batch'], queryFn: () => mesApi.orders({ status: 'planned,released,running,paused' }) });
    const [code, setCode] = useState('');
    const [size, setSize] = useState('');
    const [order, setOrder] = useState<number | ''>('');
    const [units, setUnits] = useState<Record<string, number>>({});
    const [params, setParams] = useState<Record<string, string>>({});
    const create = useMutation({
        mutationFn: () => {
            const overrides: Record<string, string> = {};
            for (const f of version?.procedure.formula ?? []) {
                if (params[f.key] !== undefined && params[f.key] !== f.default) overrides[f.key] = params[f.key];
            }
            return batchApi.create({ recipe_id: Number(rid), code: code.trim() || undefined, size: size ? Number(size) : undefined,
                order_id: order || undefined, units, parameters: overrides });
        },
        onSuccess: (b) => {
            qc.invalidateQueries({ queryKey: ['batches'] });
            showApiSuccess(t('batch.created', { code: b.code }));
            onCreated(b);
        },
        onError: (e) => showApiError(e, t('batch.create_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t('batch.new')}</DialogTitle>
                    <DialogDescription>{t('batch.new_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('batch.recipe')}>
                        <NativeSelect className="w-full" value={rid} onChange={(e) => { setRid(e.target.value ? Number(e.target.value) : ''); setUnits({}); setParams({}); }} aria-label={t('batch.recipe')}>
                            <option value="">{t('batch.pick_recipe')}</option>
                            {approved.map((r) => <option key={r.id} value={r.id}>{r.code} — {r.name} (v{r.approved?.version})</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('batch.code')}>
                        <Input value={code} onChange={(e) => setCode(e.target.value)} placeholder={t('batch.code_auto')} />
                    </Field>
                    <Field label={`${t('batch.size')}${version ? ` (${version.uom})` : ''}`}>
                        <Input inputMode="decimal" value={size} onChange={(e) => setSize(e.target.value)} placeholder={version ? String(version.batch_size) : ''} />
                    </Field>
                    <Field label={t('batch.order')}>
                        <NativeSelect className="w-full" value={order} onChange={(e) => setOrder(e.target.value ? Number(e.target.value) : '')} aria-label={t('batch.order')}>
                            <option value="">{t('batch.order_new')}</option>
                            {orders.map((o) => <option key={o.id} value={o.id}>{o.code} · {o.item}</option>)}
                        </NativeSelect>
                    </Field>
                </div>
                {approved.length === 0 && <p className="text-sm text-muted-foreground">{t('batch.no_approved')} <Link className="underline" to="/batch-recipes">{t('batch.recipes.title')}</Link></p>}
                {version && <UnitsAndFormula version={version} classes={classes} units={units} setUnits={setUnits} params={params} setParams={setParams} />}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!version || create.isPending} onClick={() => create.mutate()}>{t('batch.create')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function UnitsAndFormula({ version, classes, units, setUnits, params, setParams }: {
    version: Version; classes: { id: number; name: string; units: { asset_id: number; asset_name?: string; busy?: string }[] }[];
    units: Record<string, number>; setUnits: (u: Record<string, number>) => void;
    params: Record<string, string>; setParams: (p: Record<string, string>) => void;
}) {
    const { t } = useTranslation();
    return (
        <div className="space-y-4">
            <div className="space-y-2">
                <h3 className="text-sm font-semibold">{t('batch.units')}</h3>
                {version.procedure.unit_procedures.map((up) => {
                    const cl = classes.find((c) => c.id === up.equipment_class_id);
                    const list = cl?.units ?? [];
                    return (
                        <div key={up.key} className="grid items-center gap-2 sm:grid-cols-[1fr_1fr]">
                            <span className="text-sm">{up.name} <span className="text-muted-foreground">({cl?.name ?? '?'})</span></span>
                            <NativeSelect className="w-full" value={units[up.key] ?? (list.length === 1 ? list[0].asset_id : '')} aria-label={up.name}
                                onChange={(e) => setUnits({ ...units, [up.key]: Number(e.target.value) })}>
                                {list.length !== 1 && <option value="">{t('batch.pick_unit')}</option>}
                                {list.map((u) => <option key={u.asset_id} value={u.asset_id}>{u.asset_name}{u.busy ? ` — ${t('batch.busy', { code: u.busy })}` : ''}</option>)}
                            </NativeSelect>
                        </div>
                    );
                })}
            </div>
            {version.procedure.formula.length > 0 && (
                <div className="space-y-2">
                    <h3 className="text-sm font-semibold">{t('batch.formula')}</h3>
                    <div className="grid gap-2 sm:grid-cols-2">
                        {version.procedure.formula.map((f) => {
                            const v = params[f.key] ?? f.default;
                            const n = Number(v);
                            const out = f.type === 'number' && (Number.isNaN(n) || (f.min != null && n < f.min) || (f.max != null && n > f.max));
                            return (
                                <Field key={f.key} label={`${f.name}${f.unit ? ` (${f.unit})` : ''}`}>
                                    <Input value={v} disabled={f.fixed} onChange={(e) => setParams({ ...params, [f.key]: e.target.value })}
                                        className={cn(out && 'border-status-critical')} aria-invalid={out} />
                                    <span className={cn('text-xs', out ? 'text-status-critical' : 'text-muted-foreground')}>
                                        {f.fixed ? t('batch.fixed') : t('batch.limits', { min: f.min ?? '—', max: f.max ?? '—' })}
                                    </span>
                                </Field>
                            );
                        })}
                    </div>
                </div>
            )}
        </div>
    );
}

function BatchDetail({ id }: { id: number }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { data: b, isLoading, error, refetch } = useQuery({
        queryKey: ['batch', id],
        queryFn: () => batchApi.batch(id),
        refetchInterval: (q) => (q.state.data && (ACTIVE as string[]).includes(q.state.data.status) ? 2_000 : 10_000),
    });
    const [confirming, setConfirming] = useState<PhaseRun | null>(null);
    const [tab, setTab] = useState('procedure');
    const pdf = useMutation({
        mutationFn: () => batchApi.reportPdf(id, i18n.language.startsWith('en') ? 'en' : 'it'),
        onSuccess: (blob) => {
            const url = URL.createObjectURL(blob);
            const a = document.createElement('a');
            a.href = url;
            a.download = `batch-record-${b?.code ?? id}.pdf`;
            a.click();
            setTimeout(() => URL.revokeObjectURL(url), 5_000);
        },
        onError: (e) => showApiError(e, t('batch.pdf_failed')),
    });
    const release = useMutation({
        mutationFn: () => batchApi.release(id, ''),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['batch'] }); showApiSuccess(t('batch.release_done')); },
        onError: (e) => showApiError(e, t('batch.release_failed')),
    });
    return (
        <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')} skeleton="cards">
            {b && (
                <div className="space-y-4">
                    <PageHeader
                        title={<span className="flex flex-wrap items-center gap-3">{b.code} <BatchStateBadge state={b.status} /></span>}
                        icon={FlaskConical}
                        breadcrumbs={[{ label: t('batch.title'), to: '/batches' }, { label: b.code }]}
                        description={`${b.recipe_code} ${b.recipe_name} · v${b.version} · ${fmtNum(b.size, 3)} ${b.uom}${b.order_code ? ` · ${t('batch.order')} ${b.order_code}` : ''}`}
                        actions={<CommandBar batch={b} />}
                        secondaryActions={<>
                            <Button variant="outline" onClick={() => pdf.mutate()} disabled={pdf.isPending}><FileDown className="mr-2 size-4" />{t('batch.pdf')}</Button>
                            {(FINAL as string[]).includes(b.status) && !b.released_at && (
                                <Button variant="outline" onClick={() => release.mutate()} disabled={release.isPending || b.open_deviations > 0}
                                    title={b.open_deviations > 0 ? t('batch.release_blocked') : undefined}>
                                    <ShieldCheck className="mr-2 size-4" />{t('batch.release')}
                                </Button>
                            )}
                        </>}
                    />
                    <Summary b={b} />
                    <Tabs value={tab} onValueChange={setTab}>
                        <TabsList>
                            <TabsTrigger value="procedure">{t('batch.tab.procedure')}</TabsTrigger>
                            <TabsTrigger value="formula">{t('batch.tab.formula')}</TabsTrigger>
                            <TabsTrigger value="materials">{t('batch.tab.materials')}</TabsTrigger>
                            <TabsTrigger value="deviations">{t('batch.tab.deviations')}{b.open_deviations > 0 ? ` (${b.open_deviations})` : ''}</TabsTrigger>
                            <TabsTrigger value="record">{t('batch.tab.record')}</TabsTrigger>
                        </TabsList>
                        <TabsContent value="procedure" className="pt-3"><ProcedureView batch={b} onConfirm={setConfirming} /></TabsContent>
                        <TabsContent value="formula" className="pt-3"><FormulaTab b={b} /></TabsContent>
                        <TabsContent value="materials" className="pt-3"><MaterialsTab b={b} /></TabsContent>
                        <TabsContent value="deviations" className="pt-3"><DeviationsTab b={b} /></TabsContent>
                        <TabsContent value="record" className="pt-3">{tab === 'record' && <RecordTab b={b} />}</TabsContent>
                    </Tabs>
                    <ConfirmDialog batch={b} phase={confirming} onClose={() => setConfirming(null)} />
                </div>
            )}
        </QueryState>
    );
}

function Summary({ b }: { b: Batch }) {
    const { t } = useTranslation();
    const waiting = (b.phases ?? []).filter((p) => p.waiting);
    return (
        <div className="space-y-2">
            {b.status === 'held' && (
                <div className="flex items-start gap-2 rounded-lg border border-status-warning/60 bg-status-warning/10 p-3 text-sm" role="status">
                    <AlertTriangle className="mt-0.5 size-4 shrink-0 text-status-warning" />{t('batch.held_hint')}
                </div>
            )}
            {waiting.length > 0 && (
                <div className="flex items-start gap-2 rounded-lg border border-primary/50 bg-primary/5 p-3 text-sm" role="status">
                    <MessageSquarePlus className="mt-0.5 size-4 shrink-0 text-primary" />
                    {t('batch.waiting_hint', { phases: waiting.map((p) => p.name).join(', ') })}
                </div>
            )}
            <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
                <div className="rounded-lg border p-3"><div className="text-xs text-muted-foreground">{t('batch.progress')}</div>
                    <div className="mt-1 flex items-center gap-2"><Progress value={b.progress} /><span className="text-sm tabular-nums">{b.phases_done}/{b.phases_total}</span></div></div>
                <div className="rounded-lg border p-3"><div className="text-xs text-muted-foreground">{t('batch.started')}</div><div className="text-sm">{fmtTime(b.started_at)}</div>
                    {b.started_by && <div className="text-xs text-muted-foreground">{b.started_by}</div>}</div>
                <div className="rounded-lg border p-3"><div className="text-xs text-muted-foreground">{t('batch.ended')}</div><div className="text-sm">{fmtTime(b.ended_at)}</div></div>
                <div className="rounded-lg border p-3"><div className="text-xs text-muted-foreground">{t('batch.record')}</div>
                    <div className="text-sm">{b.released_at ? <span className="text-status-good">{t('batch.released_by', { who: b.released_by })}</span> : t('batch.events', { count: b.ebr_seq })}</div>
                    <div className="truncate font-mono text-xs text-muted-foreground" title={b.ebr_hash}>{b.ebr_hash.slice(0, 16)}…</div></div>
            </div>
        </div>
    );
}

function FormulaTab({ b }: { b: Batch }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const editable = (['idle', 'held', 'paused'] as BatchState[]).includes(b.status) && !b.released_at;
    const [values, setValues] = useState<Record<string, string>>({});
    const [reason, setReason] = useState('');
    const changed = Object.entries(values).filter(([k, v]) => b.parameters?.find((p) => p.key === k)?.value !== v);
    const save = useMutation({
        mutationFn: () => batchApi.setParameters(b.id, Object.fromEntries(changed), reason.trim()),
        onSuccess: () => { setValues({}); setReason(''); qc.invalidateQueries({ queryKey: ['batch'] }); showApiSuccess(t('batch.parameters_saved')); },
        onError: (e) => showApiError(e, t('batch.parameters_failed')),
    });
    return (
        <div className="space-y-3">
            <p className="text-sm text-muted-foreground">{editable ? t('batch.formula_editable') : t('batch.formula_locked')}</p>
            <div className="overflow-x-auto rounded-lg border">
                <Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('batch.parameter')}</TableHead><TableHead>{t('batch.value')}</TableHead><TableHead>{t('batch.unit_of_measure')}</TableHead>
                        <TableHead>{t('batch.limits_head')}</TableHead><TableHead>{t('batch.source')}</TableHead>
                    </TableRow></TableHeader>
                    <TableBody>
                        {(b.parameters ?? []).map((p) => (
                            <TableRow key={p.key}>
                                <TableCell>{p.name}<div className="font-mono text-xs text-muted-foreground">{p.key}</div></TableCell>
                                <TableCell>{editable && !p.fixed
                                    ? <Input className="h-9 w-32" value={values[p.key] ?? p.value} onChange={(e) => setValues((s) => ({ ...s, [p.key]: e.target.value }))} aria-label={p.name} />
                                    : <span className="tabular-nums">{p.value}</span>}</TableCell>
                                <TableCell>{p.unit}</TableCell>
                                <TableCell className="tabular-nums">{p.fixed ? t('batch.fixed') : `${p.min ?? '—'} … ${p.max ?? '—'}`}</TableCell>
                                <TableCell>{p.source === 'override' ? <ToneBadge tone="info">{t('batch.override')}</ToneBadge> : t('batch.default')}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
            {editable && changed.length > 0 && (
                <div className="flex flex-wrap items-end gap-2">
                    <Field label={t('batch.reason')}><Input className="w-72" value={reason} onChange={(e) => setReason(e.target.value)} /></Field>
                    <Button onClick={() => save.mutate()} disabled={save.isPending}>{t('batch.save_parameters')}</Button>
                </div>
            )}
        </div>
    );
}

function MaterialsTab({ b }: { b: Batch }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [form, setForm] = useState<{ material: string; lot: string; qty: string } | null>(null);
    const save = useMutation({
        mutationFn: () => batchApi.material(b.id, { material: form?.material ?? '', lot_code: form?.lot.trim() || undefined, quantity: Number(form?.qty) }),
        onSuccess: () => { setForm(null); qc.invalidateQueries({ queryKey: ['batch'] }); showApiSuccess(t('batch.material_saved')); },
        onError: (e) => showApiError(e, t('batch.material_failed')),
    });
    const can = b.status !== 'idle' && !b.released_at;
    const mat = b.materials?.find((m) => m.key === form?.material);
    return (
        <div className="space-y-3">
            {(b.materials ?? []).length === 0 && <EmptyState icon={Package} title={t('batch.no_materials')} />}
            <div className="grid gap-3 md:grid-cols-2">
                {(b.materials ?? []).map((m) => {
                    const over = m.tolerance_pct > 0 && m.actual > m.planned * (1 + m.tolerance_pct / 100);
                    return (
                        <div key={m.key} className="space-y-2 rounded-lg border p-3">
                            <div className="flex items-start justify-between gap-2">
                                <div><div className="font-medium">{m.name}</div><div className="text-xs text-muted-foreground">{m.article} · {t(`batch.direction.${m.direction}`)}</div></div>
                                {can && <Button size="sm" variant="outline" onClick={() => setForm({ material: m.key, lot: '', qty: '' })}><Plus className="mr-1 size-4" />{t('batch.record_lot')}</Button>}
                            </div>
                            <div className="flex items-center gap-2 text-sm tabular-nums">
                                <span className={cn(over && 'font-semibold text-status-warning')}>{fmtNum(m.actual, 3)}</span> / {fmtNum(m.planned, 3)} {m.uom}
                                {m.tolerance_pct > 0 && <span className="text-xs text-muted-foreground">±{m.tolerance_pct}%</span>}
                            </div>
                            <Progress value={m.planned ? (100 * m.actual) / m.planned : 0} />
                            {m.records.length > 0 && (
                                <ul className="space-y-1 text-xs">
                                    {m.records.map((r) => (
                                        <li key={r.id} className="flex justify-between gap-2"><span className="flex items-center gap-1"><Link2 className="size-3" />
                                            {r.lot_id ? <Link className="underline" to={`/traceability?lot=${r.lot_id}`}>{r.lot_code}</Link> : r.lot_code}</span>
                                            <span className="tabular-nums">{fmtNum(r.quantity, 3)} {r.uom} · {r.by}</span></li>
                                    ))}
                                </ul>
                            )}
                        </div>
                    );
                })}
            </div>
            <Dialog open={!!form} onOpenChange={(o) => { if (!o) setForm(null); }}>
                <DialogContent className="sm:max-w-md">
                    <DialogHeader>
                        <DialogTitle>{t('batch.record_lot')}: {mat?.name}</DialogTitle>
                        <DialogDescription>{mat?.direction === 'input' ? t('batch.lot_input_help', { article: mat?.article }) : t('batch.lot_output_help')}</DialogDescription>
                    </DialogHeader>
                    {form && (
                        <div className="grid gap-3">
                            <Field label={t('batch.lot')}><Input value={form.lot} onChange={(e) => setForm({ ...form, lot: e.target.value })}
                                placeholder={mat?.direction === 'output' ? t('batch.lot_auto') : ''} /></Field>
                            <Field label={`${t('batch.quantity')} (${mat?.uom})`}><Input inputMode="decimal" value={form.qty} onChange={(e) => setForm({ ...form, qty: e.target.value })} /></Field>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setForm(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!form || !(Number(form.qty) > 0) || (mat?.direction === 'input' && !form.lot.trim()) || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function DeviationsTab({ b }: { b: Batch }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const canQA = useCan('can_manage_recipes');
    const [adding, setAdding] = useState(false);
    const [desc, setDesc] = useState('');
    const [sev, setSev] = useState('minor');
    const [phase, setPhase] = useState('');
    const [closing, setClosing] = useState<number | null>(null);
    const [resolution, setResolution] = useState('');
    const add = useMutation({
        mutationFn: () => batchApi.addDeviation(b.id, { description: desc.trim(), severity: sev, phase: phase || undefined }),
        onSuccess: () => { setAdding(false); setDesc(''); qc.invalidateQueries({ queryKey: ['batch'] }); showApiSuccess(t('batch.deviation_saved')); },
        onError: (e) => showApiError(e, t('batch.deviation_failed')),
    });
    const close = useMutation({
        mutationFn: () => batchApi.closeDeviation(b.id, closing ?? 0, resolution.trim()),
        onSuccess: () => { setClosing(null); setResolution(''); qc.invalidateQueries({ queryKey: ['batch'] }); showApiSuccess(t('batch.deviation_closed')); },
        onError: (e) => showApiError(e, t('batch.deviation_failed')),
    });
    const tone = { minor: 'info', major: 'warning', critical: 'critical' } as const;
    return (
        <div className="space-y-3">
            {!b.released_at && <Button variant="outline" onClick={() => setAdding(true)}><AlertTriangle className="mr-2 size-4" />{t('batch.add_deviation')}</Button>}
            {(b.deviations ?? []).length === 0 ? <EmptyState icon={CheckCircle2} title={t('batch.no_deviations')} /> : (
                <ul className="space-y-2">
                    {(b.deviations ?? []).map((d) => (
                        <li key={d.id} className={cn('rounded-lg border p-3', d.status === 'open' && 'border-status-warning/60')}>
                            <div className="flex flex-wrap items-center justify-between gap-2">
                                <div className="flex flex-wrap items-center gap-2">
                                    <ToneBadge tone={tone[d.severity]}>{t(`batch.severity.${d.severity}`)}</ToneBadge>
                                    <span className="text-xs text-muted-foreground">{t(`batch.deviation_kind.${d.kind}`, d.kind)}{d.phase_key ? ` · ${d.phase_key}` : ''} · {fmtTime(d.opened_at)} · {d.opened_by}</span>
                                </div>
                                {d.status === 'open' && !b.released_at && canQA && <Button size="sm" variant="outline" onClick={() => setClosing(d.id)}>{t('batch.close_deviation')}</Button>}
                                {d.status === 'closed' && <ToneBadge tone="good">{t('batch.closed')}</ToneBadge>}
                            </div>
                            <p className="mt-1 text-sm">{d.description}</p>
                            {d.resolution && <p className="mt-1 text-xs text-muted-foreground">{t('batch.resolution')}: {d.resolution} — {d.closed_by}, {fmtTime(d.closed_at)}</p>}
                        </li>
                    ))}
                </ul>
            )}
            <Dialog open={adding} onOpenChange={setAdding}>
                <DialogContent className="sm:max-w-md">
                    <DialogHeader><DialogTitle>{t('batch.add_deviation')}</DialogTitle></DialogHeader>
                    <div className="grid gap-3">
                        <Field label={t('batch.severity_label')}>
                            <NativeSelect className="w-full" value={sev} onChange={(e) => setSev(e.target.value)}>
                                {['minor', 'major', 'critical'].map((s) => <option key={s} value={s}>{t(`batch.severity.${s}`)}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('batch.phase')}>
                            <NativeSelect className="w-full" value={phase} onChange={(e) => setPhase(e.target.value)}>
                                <option value="">—</option>
                                {(b.phases ?? []).map((p) => <option key={p.key} value={p.key}>{p.name}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('batch.description_label')}><Textarea rows={3} value={desc} onChange={(e) => setDesc(e.target.value)} /></Field>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setAdding(false)}>{t('common.cancel')}</Button>
                        <Button disabled={!desc.trim() || add.isPending} onClick={() => add.mutate()}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
            <Dialog open={closing !== null} onOpenChange={(o) => { if (!o) setClosing(null); }}>
                <DialogContent className="sm:max-w-md">
                    <DialogHeader><DialogTitle>{t('batch.close_deviation')}</DialogTitle><DialogDescription>{t('batch.close_help')}</DialogDescription></DialogHeader>
                    <Field label={t('batch.resolution')}><Textarea rows={3} value={resolution} onChange={(e) => setResolution(e.target.value)} /></Field>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setClosing(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!resolution.trim() || close.isPending} onClick={() => close.mutate()}>{t('batch.close_deviation')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function RecordTab({ b }: { b: Batch }) {
    const { t } = useTranslation();
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['batch', b.id, 'record', b.ebr_seq], queryFn: () => batchApi.record(b.id) });
    const events = useMemo(() => [...(data?.events ?? [])].reverse(), [data]);
    return (
        <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')}>
            {data && (
                <div className="space-y-3">
                    <div className={cn('flex items-start gap-2 rounded-lg border p-3 text-sm', data.verification.ok ? 'border-status-good/50 bg-status-good/5' : 'border-status-critical/60 bg-status-critical/10')}>
                        {data.verification.ok ? <ShieldCheck className="mt-0.5 size-4 text-status-good" /> : <ShieldX className="mt-0.5 size-4 text-status-critical" />}
                        <div>
                            <div className="font-medium">{data.verification.ok ? t('batch.chain_ok', { count: data.verification.events }) : t('batch.chain_broken', { seq: data.verification.broken_at, reason: data.verification.reason })}</div>
                            <div className="break-all font-mono text-xs text-muted-foreground">head {data.verification.head}</div>
                        </div>
                    </div>
                    <ol className="space-y-1">
                        {events.map((e) => (
                            <li key={e.id} className="grid gap-1 rounded-md border px-3 py-2 text-sm sm:grid-cols-[3rem_11rem_1fr]">
                                <span className="font-mono text-xs text-muted-foreground">#{e.seq}</span>
                                <span className="text-xs text-muted-foreground">{fmtTime(e.at)} · {e.by}</span>
                                <span className="min-w-0">
                                    <span className="font-medium">{t(`batch.event.${e.kind}`, e.kind)}</span>{e.phase_key && <span className="text-muted-foreground"> · {e.phase_key}</span>}
                                    <span className="block truncate text-xs text-muted-foreground" title={JSON.stringify(e.data)}>{eventText(e.data)}</span>
                                    <span className="block truncate font-mono text-xs text-muted-foreground" title={e.hash}>{e.hash}</span>
                                </span>
                            </li>
                        ))}
                    </ol>
                </div>
            )}
        </QueryState>
    );
}

function eventText(d: Record<string, unknown>): string {
    const parts: string[] = [];
    if (d.from !== undefined && d.to !== undefined) parts.push(`${d.from} → ${d.to}`);
    if (d.command) parts.push(String(d.command));
    if (d.reason) parts.push(String(d.reason));
    if (Array.isArray(d.values)) parts.push((d.values as { alias?: string; tag_id: number; value: string; ok: boolean }[]).map((v) => `${v.alias ?? v.tag_id}=${v.value}${v.ok ? ' ✓' : ' ✗'}`).join(', '));
    else if (d.values && typeof d.values === 'object') parts.push(Object.entries(d.values as Record<string, string>).map(([k, v]) => `${k}=${v}`).join(', '));
    if (d.description) parts.push(String(d.description));
    if (d.lot) parts.push(`${d.lot} ${d.quantity ?? ''} ${d.uom ?? ''}`);
    if (d.text) parts.push(String(d.text));
    if (d.key) parts.push(`${d.key}: ${d.from} → ${d.to}`);
    return parts.join(' · ');
}

export default BatchesPage;
