import { useMemo, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Download, FlaskConical, Package, Plus, Search, ShieldCheck, ShieldX } from '@/components/icons';

import { batchApi, type Batch, type BatchState, type Deviation, type PhaseRun, type Version } from '@/api/batch';
import { mesApi } from '@/api/mes';
import { useCan } from '@/components/batch/useCan';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { ACTIVE, FINAL } from '@/lib/batch';
import { fmtNum, fmtTime, fmtWhen } from '@/lib/mesFormat';
import type { StatusTone } from '@/lib/status';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput, Segmented, Toolbar } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { Field, FieldGroup } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { BatchNow } from '@/components/batch/BatchNow';
import { BatchStateBadge, CommandBar, ConfirmDialog, ProcedureView } from '@/components/batch/BatchParts';
import { LoadState } from '@/components/batch/LoadState';
import { eventText, outOf, rangeText, retryUnlessMissing, serverText, shown, unreadable } from '@/components/batch/text';
import { numberText } from '@/lib/numbers';
import { NumInput, ValueText } from '@/components/batch/NumInput';
import { cn } from '@/lib/utils';

const FILTERS: { key: string; states: string }[] = [
    { key: 'active', states: ACTIVE.join(',') },
    { key: 'idle', states: 'idle' },
    { key: 'ended', states: FINAL.join(',') },
    { key: 'all', states: '' },
];

/** The box of a table: on a phone the rows are cards and the box goes. */
const BOX = 'overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent';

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
        <div className="space-y-6">
            <PageHeader title={t('batch.title')} description={t('batch.description')}
                actions={(data.length > 0 || filter !== 'all' || !!q) && <Button onClick={() => setOpen(true)}><Plus className="size-4" />{t('batch.new')}</Button>}
                secondaryActions={<Button variant="outline" asChild><Link to="/batch-recipes">{t('batch.recipes.title')}</Link></Button>} />
            <div className="space-y-3">
                <Toolbar>
                    <Segmented label={t('batch.status')} value={filter} onValueChange={setFilter}
                        options={FILTERS.map((f) => ({ value: f.key, label: t(`batch.filter.${f.key}`) }))} />
                    <SearchInput value={q} onValueChange={setQ} placeholder={t('batch.search')} />
                </Toolbar>
                <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')}>
                    {data.length === 0 ? (
                        <div className="rounded-lg border bg-card">
                            {filter !== 'all' || q ? <EmptyState icon={Search} title={t('batch.no_match')} description={t('batch.no_match_hint')} /> : (
                                <EmptyState icon={FlaskConical} title={t('batch.empty')} description={t('batch.empty_hint')}
                                    action={<Button onClick={() => setOpen(true)}><Plus className="size-4" />{t('batch.new')}</Button>} />
                            )}
                        </div>
                    ) : (
                        <div className={BOX}>
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('batch.code')}</TableHead>
                                        <TableHead>{t('batch.recipe')}</TableHead>
                                        <TableHead>{t('batch.status')}</TableHead>
                                        <TableHead>{t('batch.attention')}</TableHead>
                                        <TableHead className="w-48">{t('batch.progress')}</TableHead>
                                        <TableHead className="md:max-lg:hidden">{t('batch.unit')}</TableHead>
                                        <TableHead className="text-right">{t('batch.size')}</TableHead>
                                        <TableHead className="max-xl:hidden">{t('batch.started')}</TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {data.map((b) => (
                                        <TableRow key={b.id} className="cursor-pointer" onClick={() => navigate(`/batches/${b.id}`)}>
                                            <TableCell className="whitespace-nowrap font-medium"><Link className="text-primary hover:underline" to={`/batches/${b.id}`} onClick={(e) => e.stopPropagation()}>{b.code}</Link></TableCell>
                                            <TableCell className="whitespace-nowrap"><span>{b.recipe_name}<span className="block text-xs text-muted-foreground">{b.recipe_code}, {t('batch.version', { v: b.version })}</span></span></TableCell>
                                            <TableCell><BatchStateBadge state={b.status} /></TableCell>
                                            <TableCell className={cn(b.prompts <= 0 && b.open_deviations <= 0 && (b.released_at || !(FINAL as string[]).includes(b.status)) && 'max-sm:hidden!')}><Attention b={b} /></TableCell>
                                            <TableCell>
                                                <div className="flex w-full items-center justify-end gap-3">
                                                    <RangeBar value={b.progress} className="max-sm:max-w-32" />
                                                    <span className="shrink-0 whitespace-nowrap text-right sm:w-20">{t('batch.phases_of', { done: b.phases_done, total: b.phases_total })}</span>
                                                </div>
                                            </TableCell>
                                            <TableCell className="md:max-lg:hidden">{[...new Set(Object.values(b.unit_names))].join(', ')}</TableCell>
                                            <TableCell className="whitespace-nowrap text-right"><span>{fmtNum(b.size, 3)}<span className="text-muted-foreground"> {b.uom}</span></span></TableCell>
                                            <TableCell className="whitespace-nowrap max-xl:hidden max-sm:hidden!">{fmtWhen(b.started_at)}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                </QueryState>
            </div>
            {open && <NewBatchDialog onClose={() => setOpen(false)} onCreated={(b) => navigate(`/batches/${b.id}`)} />}
        </div>
    );
}

/** What a batch wants from somebody, or that its record is released. */
function Attention({ b }: { b: Batch }) {
    const { t } = useTranslation();
    if (b.prompts <= 0 && b.open_deviations <= 0) {
        if (!b.released_at && (FINAL as string[]).includes(b.status)) return <span className="whitespace-nowrap">{t('batch.now.to_release')}</span>;
        return <span className="text-muted-foreground">{b.released_at ? t('batch.released') : '–'}</span>;
    }
    return (
        <div className="flex gap-1.5 max-xl:flex-wrap max-sm:justify-end">
            {b.prompts > 0 && <ToneBadge tone="info">{t('batch.prompts', { count: b.prompts })}</ToneBadge>}
            {b.open_deviations > 0 && <ToneBadge tone="warning">{t('batch.deviations_open', { count: b.open_deviations })}</ToneBadge>}
        </div>
    );
}

/** A new batch: an approved recipe, its size, the unit of each unit
 * procedure, the formula within its limits, the order it makes. */
export function NewBatchDialog({ onClose, onCreated, recipeId }: { onClose: () => void; onCreated: (b: Batch) => void; recipeId?: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: recipes = [], isLoading: loadingRecipes } = useQuery({ queryKey: ['batch-recipes', ''], queryFn: () => batchApi.recipes() });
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
    const [size, setSize] = useState<number | null>(null);
    const [order, setOrder] = useState<number | ''>('');
    const [units, setUnits] = useState<Record<string, number>>({});
    const [params, setParams] = useState<Record<string, string>>({});
    // A class with one unit is chosen by itself; among more, the server refuses to guess.
    const unitToChoose = !!version?.procedure.unit_procedures.some((up) => !units[up.key] && (classes.find((c) => c.id === up.equipment_class_id)?.units ?? []).length > 1);
    const create = useMutation({
        mutationFn: () => {
            const overrides: Record<string, string> = {};
            for (const f of version?.procedure.formula ?? []) {
                if (params[f.key] !== undefined && params[f.key] !== f.default) overrides[f.key] = params[f.key];
            }
            return batchApi.create({ recipe_id: Number(rid), code: code.trim() || undefined, size: size || undefined,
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
            <DialogContent className="sm:max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t('batch.new')}</DialogTitle>
                    <DialogDescription>{t('batch.new_help')}</DialogDescription>
                </DialogHeader>
                {approved.length === 0 && !loadingRecipes ? (
                    <Alert variant="info"><AlertDescription>{t('batch.no_approved')} <Link className="font-medium text-primary hover:underline" to="/batch-recipes">{t('batch.go_recipes')}</Link></AlertDescription></Alert>
                ) : (
                    <div className="space-y-5">
                        <FieldGroup title={t('batch.group_what')}>
                            <Field label={t('batch.recipe')} className="sm:col-span-2">
                                <NativeSelect className="w-full" value={rid} onChange={(e) => { setRid(e.target.value ? Number(e.target.value) : ''); setUnits({}); setParams({}); }}>
                                    <option value="">{t('batch.pick_recipe')}</option>
                                    {approved.map((r) => <option key={r.id} value={r.id}>{r.code} {r.name} ({t('batch.version', { v: r.approved?.version })})</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={<>{t('batch.size')}{version && <span className="font-normal text-muted-foreground"> ({version.uom})</span>}</>}>
                                <NumInput value={size} onChange={setSize} placeholder={version ? numberText(version.batch_size) : ''} />
                            </Field>
                            <Field label={t('batch.code')}>
                                <Input value={code} onChange={(e) => setCode(e.target.value)} placeholder={t('batch.code_auto')} />
                            </Field>
                            <Field label={t('batch.order')} className="sm:col-span-2">
                                <NativeSelect className="w-full" value={order} onChange={(e) => setOrder(e.target.value ? Number(e.target.value) : '')}>
                                    <option value="">{t('batch.order_new')}</option>
                                    {orders.map((o) => <option key={o.id} value={o.id}>{[o.code, o.item].filter(Boolean).join(', ')}</option>)}
                                </NativeSelect>
                            </Field>
                        </FieldGroup>
                        {version && <UnitsAndFormula version={version} classes={classes} units={units} setUnits={setUnits} params={params} setParams={setParams} />}
                    </div>
                )}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!version || unitToChoose || unreadable([size, params]) || create.isPending} onClick={() => create.mutate()}>{t('batch.create')}</Button>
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
        <>
            <FieldGroup title={t('batch.units')}>
                {version.procedure.unit_procedures.map((up) => {
                    const cl = classes.find((c) => c.id === up.equipment_class_id);
                    const list = cl?.units ?? [];
                    return (
                        <Field key={up.key} label={up.name}>
                            <NativeSelect className="w-full" value={units[up.key] ?? (list.length === 1 ? list[0].asset_id : '')}
                                onChange={(e) => setUnits({ ...units, [up.key]: Number(e.target.value) })}>
                                {list.length !== 1 && <option value="">{t('batch.pick_unit_of', { name: cl?.name ?? '?' })}</option>}
                                {list.map((u) => <option key={u.asset_id} value={u.asset_id}>{u.asset_name}{u.busy ? ` (${t('batch.busy', { code: u.busy })})` : ''}</option>)}
                            </NativeSelect>
                        </Field>
                    );
                })}
            </FieldGroup>
            {version.procedure.formula.length > 0 && (
                <FieldGroup title={t('batch.formula')}>
                    {version.procedure.formula.map((f) => {
                        const v = params[f.key] ?? f.default;
                        const n = Number(v);
                        const out = f.type === 'number' && (Number.isNaN(n) || (f.min != null && n < f.min) || (f.max != null && n > f.max));
                        const range = rangeText(t, f.min, f.max, f.unit);
                        return (
                            <Field key={f.key} label={<>{f.name}{f.unit && <span className="font-normal text-muted-foreground"> ({f.unit})</span>}</>}
                                error={unreadable(v) && t('tags.problem.bad_number')}
                                hint={f.fixed ? t('batch.fixed_by_recipe') : out ? <span className="font-medium text-status-critical">{range || t('batch.not_number')}</span> : range}>
                                {f.type === 'number'
                                    ? <ValueText value={v} disabled={f.fixed} inputMode="decimal" aria-invalid={out || undefined} onChange={(x) => setParams({ ...params, [f.key]: x })} />
                                    : <Input value={v} disabled={f.fixed} onChange={(e) => setParams({ ...params, [f.key]: e.target.value })} />}
                            </Field>
                        );
                    })}
                </FieldGroup>
            )}
        </>
    );
}

function BatchDetail({ id }: { id: number }) {
    const { t, i18n } = useTranslation();
    const { data: b, isLoading, error, refetch, dataUpdatedAt } = useQuery({
        queryKey: ['batch', id],
        queryFn: () => batchApi.batch(id),
        retry: retryUnlessMissing,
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
    if (!b) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('batch.one')} breadcrumbs={[{ label: t('batch.title'), to: '/batches' }, { label: `#${id}` }]} />
                <LoadState isLoading={isLoading} error={error} onRetry={() => void refetch()} missing={t('batch.missing')} back={{ to: '/batches', label: t('batch.all') }} skeleton="cards" />
            </div>
        );
    }
    const ended = (FINAL as string[]).includes(b.status);
    const pdfButton = <Button variant="outline" onClick={() => pdf.mutate()} disabled={pdf.isPending}><Download className="size-4" />{t('batch.pdf')}</Button>;
    return (
        <div className="space-y-6">
            <PageHeader
                title={<span className="flex flex-wrap items-center gap-x-4 gap-y-1">{b.code} <BatchStateBadge state={b.status} /></span>}
                breadcrumbs={[{ label: t('batch.title'), to: '/batches' }, { label: b.code }]}
                description={`${b.recipe_name} (${b.recipe_code}, ${t('batch.version', { v: b.version })}), ${fmtNum(b.size, 3)} ${b.uom}`}
                actions={!ended && <CommandBar batch={b} />}
            />
            {/* A control screen never shows old figures as if they were now. */}
            {error && (
                <Alert variant="destructive"><AlertTriangle aria-hidden /><AlertDescription className="flex flex-wrap items-center justify-between gap-2">
                    {t('batch.stale', { at: new Date(dataUpdatedAt).toLocaleTimeString(i18n.language) })}
                    <Button size="sm" variant="outline" onClick={() => void refetch()}>{t('common.retry')}</Button>
                </AlertDescription></Alert>
            )}
            {b.status === 'held' && (
                <Alert variant="warning"><AlertTriangle aria-hidden /><AlertDescription>{t('batch.held_hint')}</AlertDescription></Alert>
            )}
            <BatchNow b={b} onConfirm={setConfirming} onDeviations={() => setTab('deviations')} pdf={pdfButton} />
            <Tabs value={tab} onValueChange={setTab}>
                <TabsList>
                    <TabsTrigger value="procedure">{t('batch.tab.procedure')}</TabsTrigger>
                    <TabsTrigger value="formula">{t('batch.tab.formula')}</TabsTrigger>
                    <TabsTrigger value="materials">{t('batch.tab.materials')}</TabsTrigger>
                    <TabsTrigger value="deviations">{t('batch.tab.deviations')}{b.open_deviations > 0 ? ` (${b.open_deviations})` : ''}</TabsTrigger>
                    <TabsTrigger value="record">{t('batch.tab.record')}</TabsTrigger>
                </TabsList>
                <TabsContent value="procedure"><ProcedureView batch={b} onConfirm={setConfirming} /></TabsContent>
                <TabsContent value="formula"><FormulaTab b={b} /></TabsContent>
                <TabsContent value="materials"><MaterialsTab b={b} /></TabsContent>
                <TabsContent value="deviations"><DeviationsTab b={b} /></TabsContent>
                <TabsContent value="record">{tab === 'record' && <RecordTab b={b} pdf={ended ? null : pdfButton} />}</TabsContent>
            </Tabs>
            <ConfirmDialog batch={b} phase={confirming} onClose={() => setConfirming(null)} />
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
    if ((b.parameters ?? []).length === 0) return <Quiet>{t('batch.no_formula')}</Quiet>;
    return (
        <div className="space-y-3">
            {!(FINAL as string[]).includes(b.status) && <p className="text-sm text-muted-foreground">{editable ? t('batch.formula_editable') : t('batch.formula_locked')}</p>}
            <div className={BOX}>
                <Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('batch.parameter')}</TableHead><TableHead className={cn('text-right', editable && 'sm:pr-24')}>{t('batch.value')}</TableHead>
                        <TableHead className="pl-8">{t('batch.limits_head')}</TableHead><TableHead>{t('batch.source')}</TableHead>
                    </TableRow></TableHeader>
                    <TableBody>
                        {(b.parameters ?? []).map((p) => {
                            const v = values[p.key] ?? p.value;
                            const out = p.type === 'number' && outOf(v, p.min, p.max);
                            return (
                                <TableRow key={p.key}>
                                    <TableCell className="font-medium">{p.name}</TableCell>
                                    <TableCell className="whitespace-nowrap text-right">
                                        {editable && !p.fixed
                                            ? <span className="inline-flex items-center gap-2">{p.type === 'number'
                                                ? <ValueText className="w-28 text-right" inputMode="decimal" aria-invalid={out || undefined} value={v} onChange={(x) => setValues((s) => ({ ...s, [p.key]: x }))} aria-label={p.name} />
                                                : <Input className="w-28 text-right" value={v} onChange={(e) => setValues((s) => ({ ...s, [p.key]: e.target.value }))} aria-label={p.name} />}
                                                <span className="text-left text-muted-foreground sm:w-16">{p.unit}</span></span>
                                            : <span className={cn(editable && 'sm:mr-[4.5rem] sm:pr-3')}><span className="font-medium">{shown(p.value)}</span>{p.unit && <span className="text-muted-foreground"> {p.unit}</span>}</span>}
                                    </TableCell>
                                    <TableCell className={cn('sm:pl-8', out && 'font-medium text-status-critical')}>{p.fixed ? t('batch.fixed') : rangeText(t, p.min, p.max, p.unit) || '–'}</TableCell>
                                    <TableCell>{p.source === 'override' ? <span className="font-medium">{t('batch.override', { value: [shown(p.default), p.unit].filter(Boolean).join(' ') })}</span> : <span className="text-muted-foreground">{t('batch.from_recipe')}</span>}</TableCell>
                                </TableRow>
                            );
                        })}
                    </TableBody>
                </Table>
            </div>
            {editable && changed.length > 0 && (
                <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
                    <Field label={t('batch.reason')} className="w-full sm:w-96"><Input value={reason} onChange={(e) => setReason(e.target.value)} placeholder={t('batch.reason_hint')} /></Field>
                    <Button type="submit" className="max-sm:h-11 max-sm:w-full" disabled={unreadable(values) || save.isPending}>{t('batch.save_parameters')}</Button>
                    {unreadable(values) && <p role="alert" className="w-full text-sm font-medium text-status-critical">{t('tags.problem.bad_number')}</p>}
                </form>
            )}
        </div>
    );
}

/** A sentence where there would be a table: the batch has none of it, and nothing is wanted. */
const Quiet = ({ children }: { children: ReactNode }) => <p className="rounded-lg border bg-card px-4 py-6 text-center text-sm text-muted-foreground">{children}</p>;

function MaterialsTab({ b }: { b: Batch }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [form, setForm] = useState<{ material: string; lot: string; qty: number | null } | null>(null);
    const save = useMutation({
        mutationFn: () => batchApi.material(b.id, { material: form?.material ?? '', lot_code: form?.lot.trim() || undefined, quantity: form?.qty ?? 0 }),
        onSuccess: () => { setForm(null); qc.invalidateQueries({ queryKey: ['batch'] }); showApiSuccess(t('batch.material_saved')); },
        onError: (e) => showApiError(e, t('batch.material_failed')),
    });
    const can = b.status !== 'idle' && !b.released_at;
    const mat = b.materials?.find((m) => m.key === form?.material);
    const list = b.materials ?? [];
    if (list.length === 0) return <div className="rounded-lg border bg-card"><EmptyState icon={Package} title={t('batch.no_materials')} description={t('batch.no_materials_hint')} /></div>;
    return (
        <div>
            <div className={BOX}>
                <Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('batch.material')}</TableHead><TableHead>{t('batch.direction_label')}</TableHead><TableHead>{t('batch.lots')}</TableHead>
                        <TableHead className="w-72">{t('batch.recorded')}</TableHead>{can && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}
                    </TableRow></TableHeader>
                    <TableBody>
                        {list.map((m) => {
                            const over = m.tolerance_pct > 0 && m.actual > m.planned * (1 + m.tolerance_pct / 100);
                            return (
                                <TableRow key={m.key}>
                                    <TableCell><span className="font-medium">{m.name}{m.article && <span className="block text-xs font-normal text-muted-foreground">{m.article}</span>}</span></TableCell>
                                    <TableCell>{t(`batch.direction.${m.direction}`)}</TableCell>
                                    <TableCell>
                                        {m.records.length === 0 ? <span className="text-muted-foreground">–</span> : (
                                            <ul className="space-y-1">
                                                {m.records.map((r) => (
                                                    <li key={r.id}>
                                                        {r.lot_id ? <Link className="font-medium text-primary hover:underline" to={`/traceability?lot=${r.lot_id}`}>{r.lot_code}</Link> : <span className="font-medium">{r.lot_code}</span>}
                                                        {' '}<span className="whitespace-nowrap">{fmtNum(r.quantity, 3)} {r.uom}</span> <span className="whitespace-nowrap text-xs text-muted-foreground">{r.by}</span>
                                                    </li>
                                                ))}
                                            </ul>
                                        )}
                                    </TableCell>
                                    <TableCell>
                                        <div className="w-full space-y-1.5 max-sm:max-w-48">
                                            <p className="whitespace-nowrap"><span className={cn('font-medium', over && 'text-status-warning')}>{fmtNum(m.actual, 3)}</span>
                                                <span className="text-muted-foreground"> {t('vx.panel.of', { total: fmtNum(m.planned, 3) })} {m.uom}{m.tolerance_pct > 0 && ` (±${fmtNum(m.tolerance_pct, 2)} %)`}</span></p>
                                            <RangeBar value={m.planned ? (100 * m.actual) / m.planned : 0} tone={over ? 'warning' : 'neutral'} />
                                            {over && <p className="text-xs font-medium text-status-warning">{t('batch.over_tolerance')}</p>}
                                        </div>
                                    </TableCell>
                                    {can && <TableCell className="text-right"><Button size="sm" variant="outline" className="max-sm:h-11 max-sm:w-full" onClick={() => setForm({ material: m.key, lot: '', qty: null })}>{t('batch.record_lot')}</Button></TableCell>}
                                </TableRow>
                            );
                        })}
                    </TableBody>
                </Table>
            </div>
            <Dialog open={!!form} onOpenChange={(o) => { if (!o) setForm(null); }}>
                <DialogContent className="sm:max-w-md">
                    <DialogHeader>
                        <DialogTitle>{t('batch.record_lot_of', { name: mat?.name })}</DialogTitle>
                        <DialogDescription>{mat?.direction === 'input' ? mat.article ? t('batch.lot_input_help', { article: mat.article }) : t('batch.lot_input_any') : t('batch.lot_output_help')}</DialogDescription>
                    </DialogHeader>
                    {form && (
                        <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_9rem]">
                            <Field label={t('batch.lot')}><Input value={form.lot} onChange={(e) => setForm({ ...form, lot: e.target.value })}
                                placeholder={mat?.direction === 'output' ? t('batch.lot_auto') : ''} /></Field>
                            <Field label={<>{t('batch.quantity')}<span className="font-normal text-muted-foreground"> ({mat?.uom})</span></>}>
                                <NumInput value={form.qty} onChange={(qty) => setForm({ ...form, qty })} /></Field>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setForm(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!form || !((form.qty ?? 0) > 0) || (mat?.direction === 'input' && !form.lot.trim()) || save.isPending} onClick={() => save.mutate()}>{t('batch.record_lot')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

const SEVERITY_TONE: Record<string, StatusTone> = { minor: 'neutral', major: 'warning', critical: 'critical' };

function DeviationsTab({ b }: { b: Batch }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const canQA = useCan('can_manage_recipes');
    const [adding, setAdding] = useState(false);
    const [desc, setDesc] = useState('');
    const [sev, setSev] = useState('minor');
    const [phase, setPhase] = useState('');
    const [closing, setClosing] = useState<number | null>(null);
    const said = (d?: Deviation) => (!d ? '' : d.kind === 'manual' ? d.description : serverText(t, d.description));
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
    const list = b.deviations ?? [];
    const phaseName = (k?: string) => b.phases?.find((p) => p.key === k)?.name ?? k;
    return (
        <div className="space-y-3">
            {list.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={ShieldCheck} title={t('batch.no_deviations')} description={t('batch.no_deviations_hint')}
                        action={!b.released_at ? <Button variant="outline" onClick={() => setAdding(true)}>{t('batch.add_deviation')}</Button> : undefined} />
                </div>
            ) : (
                <>
                    {!b.released_at && <div className="flex justify-end"><Button variant="outline" onClick={() => setAdding(true)}>{t('batch.add_deviation')}</Button></div>}
                    <ul className="divide-y rounded-lg border bg-card">
                        {list.map((d) => {
                            const open = d.status === 'open';
                            return (
                                <li key={d.id} className="grid gap-x-4 gap-y-2 px-4 py-3 text-sm sm:grid-cols-[7rem_minmax(0,1fr)_auto]">
                                    <div><ToneBadge tone={open ? SEVERITY_TONE[d.severity] : 'neutral'}>{t(`batch.severity.${d.severity}`)}</ToneBadge></div>
                                    <div className="min-w-0 space-y-1">
                                        <p className="font-medium">{said(d)}</p>
                                        <p className="text-muted-foreground">{[t(`batch.deviation_kind.${d.kind}`, d.kind), phaseName(d.phase_key), d.opened_by === 'system' ? t('batch.system') : d.opened_by, fmtWhen(d.opened_at)].filter(Boolean).join(', ')}</p>
                                        {d.resolution && (
                                            <p>{t('batch.resolution')}: {d.resolution} <span className="text-muted-foreground">({d.closed_by}, {fmtWhen(d.closed_at)})</span></p>
                                        )}
                                    </div>
                                    <div className="sm:text-right">
                                        {open && !b.released_at && canQA ? <Button size="sm" variant="outline" className="max-sm:h-11 max-sm:w-full" onClick={() => setClosing(d.id)}>{t('batch.close_deviation')}</Button>
                                            : <span className="text-muted-foreground">{t(open ? 'batch.open' : 'batch.closed')}</span>}
                                    </div>
                                </li>
                            );
                        })}
                    </ul>
                </>
            )}
            <Dialog open={adding} onOpenChange={setAdding}>
                <DialogContent className="sm:max-w-lg">
                    <DialogHeader><DialogTitle>{t('batch.add_deviation')}</DialogTitle></DialogHeader>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('batch.severity_label')}>
                            <NativeSelect className="w-full" value={sev} onChange={(e) => setSev(e.target.value)}>
                                {['minor', 'major', 'critical'].map((s) => <option key={s} value={s}>{t(`batch.severity.${s}`)}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('batch.phase')} optional>
                            <NativeSelect className="w-full" value={phase} onChange={(e) => setPhase(e.target.value)}>
                                <option value="">{t('batch.whole_batch')}</option>
                                {(b.phases ?? []).map((p) => <option key={p.key} value={p.key}>{p.name}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('batch.what_happened')} className="sm:col-span-2"><Textarea rows={3} value={desc} onChange={(e) => setDesc(e.target.value)} /></Field>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setAdding(false)}>{t('common.cancel')}</Button>
                        <Button disabled={!desc.trim() || add.isPending} onClick={() => add.mutate()}>{t('batch.save_deviation')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
            <Dialog open={closing !== null} onOpenChange={(o) => { if (!o) setClosing(null); }}>
                <DialogContent className="sm:max-w-lg">
                    <DialogHeader><DialogTitle>{t('batch.close_deviation')}</DialogTitle><DialogDescription>{said(list.find((d) => d.id === closing))}</DialogDescription></DialogHeader>
                    <Field label={t('batch.resolution')} hint={t('batch.close_help')}><Textarea rows={3} value={resolution} onChange={(e) => setResolution(e.target.value)} /></Field>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setClosing(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!resolution.trim() || close.isPending} onClick={() => close.mutate()}>{t('batch.close_deviation')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

/** The electronic record: whether its chain of hashes holds, then every event, the last first. */
function RecordTab({ b, pdf }: { b: Batch; pdf: ReactNode }) {
    const { t } = useTranslation();
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['batch', b.id, 'record', b.ebr_seq], queryFn: () => batchApi.record(b.id) });
    const events = useMemo(() => [...(data?.events ?? [])].reverse(), [data]);
    const phaseName = (k?: string) => b.phases?.find((p) => p.key === k)?.name ?? k;
    const v = data?.verification;
    return (
        <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')}>
            {v && (
                <div className="space-y-4">
                    {pdf && <div className="flex justify-end">{pdf}</div>}
                    <Alert variant={v.ok ? 'default' : 'destructive'}>
                        {v.ok ? <ShieldCheck aria-hidden /> : <ShieldX aria-hidden />}
                        <AlertDescription>
                            <p className="font-medium">{v.ok ? t('batch.chain_ok', { count: v.events }) : t('batch.chain_broken', { seq: v.broken_at, reason: v.reason })}</p>
                            <p className="mt-0.5 text-xs text-muted-foreground">{t('batch.last_hash')} <span className="break-all font-mono">{v.head}</span></p>
                        </AlertDescription>
                    </Alert>
                    <ol className="divide-y rounded-lg border bg-card">
                        {events.map((e) => (
                            <li key={e.id} className="grid gap-x-4 gap-y-0.5 px-4 py-2.5 text-sm sm:grid-cols-[2rem_minmax(0,1fr)_12rem]">
                                <span className="text-muted-foreground max-sm:hidden">{e.seq}</span>
                                <div className="min-w-0">
                                    <p><span className="font-medium">{t(`batch.event.${e.kind}`, e.kind)}</span>{e.phase_key && <span>, {phaseName(e.phase_key)}</span>}</p>
                                    <p className="break-words text-muted-foreground" title={JSON.stringify(e.data)}>{eventText(t, e, b)}</p>
                                </div>
                                <div className="min-w-0 text-xs text-muted-foreground sm:text-right">
                                    <p><time dateTime={e.at}>{fmtTime(e.at)}</time>, {e.by === 'system' ? t('batch.system') : e.by}</p>
                                    <p className="truncate font-mono" title={e.hash}>{e.hash.slice(0, 16)}</p>
                                </div>
                            </li>
                        ))}
                    </ol>
                </div>
            )}
        </QueryState>
    );
}

export default BatchesPage;
