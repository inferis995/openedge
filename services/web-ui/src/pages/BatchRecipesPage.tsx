import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Archive, BookOpenCheck, GitCompare, Plus, Search, Trash2 } from '@/components/icons';

import { batchApi, type HistoryEntry, type Procedure, type Version, type VersionAction, type VersionInfo, type VersionStatus } from '@/api/batch';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { changeValue, groupChanges } from '@/lib/batch';
import { fmtNum, fmtWhen } from '@/lib/mesFormat';
import { confirmAction } from '@/lib/confirm';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { FormulaEditor, MaterialsEditor, ProcedureEditor } from '@/components/batch/RecipeEditor';
import { FormulaSheet, MaterialsSheet, ProcedureDocument } from '@/components/batch/RecipeDocument';
import { NumInput } from '@/components/batch/NumInput';
import { LoadState } from '@/components/batch/LoadState';
import { problemText, retryUnlessMissing, serverText, unreadable } from '@/components/batch/text';
import { useCan } from '@/components/batch/useCan';
import { NewBatchDialog } from '@/pages/BatchesPage';
import type { StatusTone } from '@/lib/status';

const VERSION_TONE: Record<VersionStatus, StatusTone> = { draft: 'neutral', review: 'info', approved: 'good', obsolete: 'neutral' };

/** The box of a table: on a phone the rows are cards and the box goes. */
const BOX = 'overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent';

export function VersionBadge({ status }: { status: VersionStatus }) {
    const { t } = useTranslation();
    return <ToneBadge tone={VERSION_TONE[status]}>{t(`batch.version_status.${status}`)}</ToneBadge>;
}

const BatchRecipesPage = () => {
    const { id } = useParams();
    return id ? <RecipeDetail id={Number(id)} /> : <RecipeList />;
};

function RecipeList() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const qc = useQueryClient();
    const canEdit = useCan('can_manage_recipes');
    const [q, setQ] = useState('');
    const [open, setOpen] = useState(false);
    const [form, setForm] = useState({ code: '', name: '', product: '', batch_size: 100 as number | null, uom: 'kg' });
    const { data = [], isLoading, error, refetch } = useQuery({ queryKey: ['batch-recipes', q], queryFn: () => batchApi.recipes(q) });
    const create = useMutation({
        mutationFn: () => batchApi.createRecipe({ ...form, batch_size: form.batch_size || 1 }),
        onSuccess: (r) => {
            qc.invalidateQueries({ queryKey: ['batch-recipes'] });
            showApiSuccess(t('batch.recipes.created', { code: r.recipe.code }));
            navigate(`/batch-recipes/${r.recipe.id}`);
        },
        onError: (e) => showApiError(e, t('batch.recipes.create_failed')),
    });
    return (
        <div className="space-y-6">
            <PageHeader title={t('batch.recipes.title')} description={t('batch.recipes.description')}
                actions={canEdit && (data.length > 0 || !!q) && <Button onClick={() => setOpen(true)}><Plus className="size-4" />{t('batch.recipes.new')}</Button>}
                secondaryActions={<Button variant="outline" asChild><Link to="/batch-equipment">{t('batch.equipment.title')}</Link></Button>} />
            <div className="space-y-3">
                <Toolbar><SearchInput className="sm:w-72" value={q} onValueChange={setQ} placeholder={t('batch.recipes.search')} /></Toolbar>
                <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')}>
                    {data.length === 0 ? (
                        <div className="rounded-lg border bg-card">
                            {q ? <EmptyState icon={Search} title={t('batch.recipes.no_match')} description={t('batch.recipes.no_match_hint')} /> : (
                                <EmptyState icon={BookOpenCheck} title={t('batch.recipes.empty')} description={t('batch.recipes.empty_hint')}
                                    action={canEdit ? <Button onClick={() => setOpen(true)}><Plus className="size-4" />{t('batch.recipes.new')}</Button> : undefined} />
                            )}
                        </div>
                    ) : (
                        <div className={BOX}>
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('batch.code')}</TableHead><TableHead>{t('batch.recipes.name')}</TableHead>
                                    <TableHead>{t('batch.recipes.product')}</TableHead>
                                    <TableHead>{t('batch.recipes.approved')}</TableHead><TableHead>{t('batch.recipes.latest')}</TableHead>
                                </TableRow></TableHeader>
                                <TableBody>
                                    {data.map((r) => (
                                        <TableRow key={r.id} className="cursor-pointer" onClick={() => navigate(`/batch-recipes/${r.id}`)}>
                                            <TableCell className="whitespace-nowrap font-medium"><Link className="text-primary hover:underline" to={`/batch-recipes/${r.id}`} onClick={(e) => e.stopPropagation()}>{r.code}</Link></TableCell>
                                            <TableCell>{r.name}</TableCell>
                                            <TableCell>{r.product || <span className="text-muted-foreground">–</span>}</TableCell>
                                            <TableCell>{r.approved
                                                ? <span>{t('batch.recipes.version_n', { v: r.approved.version })}{r.approved.approved_by && <span className="block text-xs text-muted-foreground">{t('batch.recipes.who_when', { who: r.approved.approved_by, at: fmtWhen(r.approved.approved_at) })}</span>}</span>
                                                : <span className="text-muted-foreground">{t('batch.recipes.none_approved')}</span>}</TableCell>
                                            <TableCell>{r.latest && <span className="inline-flex flex-wrap items-center gap-x-3 gap-y-1 max-sm:justify-end">{t('batch.recipes.version_n', { v: r.latest.version })} <VersionBadge status={r.latest.status} /></span>}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                </QueryState>
            </div>
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="sm:max-w-lg">
                    <DialogHeader><DialogTitle>{t('batch.recipes.new')}</DialogTitle><DialogDescription>{t('batch.recipes.new_help')}</DialogDescription></DialogHeader>
                    <div className="grid gap-4 sm:grid-cols-[10rem_minmax(0,1fr)]">
                        <Field label={t('batch.code')}><Input value={form.code} onChange={(e) => setForm({ ...form, code: e.target.value })} /></Field>
                        <Field label={t('batch.recipes.name')}><Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
                        <Field label={t('batch.recipes.product')} optional className="sm:col-span-2"><Input value={form.product} onChange={(e) => setForm({ ...form, product: e.target.value })} placeholder={t('batch.recipes.product_hint')} /></Field>
                        <div className="grid grid-cols-[10rem_6rem] gap-4 sm:col-span-2">
                            <Field label={t('batch.recipes.batch_size')}><NumInput value={form.batch_size} onChange={(n) => setForm({ ...form, batch_size: n })} /></Field>
                            <Field label={t('batch.unit_of_measure')}><Input value={form.uom} onChange={(e) => setForm({ ...form, uom: e.target.value })} /></Field>
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
                        <Button disabled={!form.code.trim() || !form.name.trim() || unreadable(form.batch_size) || create.isPending} onClick={() => create.mutate()}>{t('batch.recipes.create')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function RecipeDetail({ id }: { id: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const navigate = useNavigate();
    const [params, setParams] = useSearchParams();
    const canEdit = useCan('can_manage_recipes');
    const canRun = useCan('can_write_tags');
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['batch-recipe', id], queryFn: () => batchApi.recipe(id), retry: retryUnlessMissing });
    const recipe = data?.recipe;
    const versions = recipe?.versions ?? [];
    const selected = Number(params.get('v')) || recipe?.latest?.version || 0;
    const [running, setRunning] = useState(false);
    const del = useMutation({
        mutationFn: () => batchApi.deleteRecipe(id),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['batch-recipes'] }); navigate('/batch-recipes'); },
        onError: (e) => showApiError(e, t('batch.recipes.delete_failed')),
    });
    if (!recipe) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('batch.recipes.one')} breadcrumbs={[{ label: t('batch.recipes.title'), to: '/batch-recipes' }, { label: `#${id}` }]} />
                <LoadState isLoading={isLoading} error={error} onRetry={() => void refetch()} missing={t('batch.recipes.missing')} back={{ to: '/batch-recipes', label: t('batch.recipes.all') }} skeleton="form" />
            </div>
        );
    }
    const status = versions.find((v) => v.version === selected)?.status;
    return (
        <div className="space-y-6">
            <PageHeader title={recipe.name}
                breadcrumbs={[{ label: t('batch.recipes.title'), to: '/batch-recipes' }, { label: recipe.code }]}
                description={recipe.product && recipe.product !== recipe.code ? t('batch.recipes.for_product', { code: recipe.code, product: recipe.product }) : [recipe.code, recipe.description].filter(Boolean).join(', ')}
                actions={<>
                    {recipe.approved && canRun && <Button variant={status === 'approved' ? 'default' : 'outline'} onClick={() => setRunning(true)}>{t('batch.new')}</Button>}
                    <MoreActions actions={[canEdit && !recipe.approved && versions.every((v) => v.status !== 'obsolete') && {
                        id: 'delete', label: t('batch.recipes.delete'), icon: Trash2, destructive: true, onSelect: async () => {
                            if (await confirmAction({ title: t('batch.recipes.delete_title', { code: recipe.code }), destructive: true })) del.mutate();
                        },
                    }]} />
                </>} />
            {selected > 0 && <VersionView recipeId={id} version={selected} canEdit={canEdit} versions={versions}
                openVersion={versions.some((v) => v.status === 'draft' || v.status === 'review')}
                onVersion={(v) => setParams({ v: String(v) })} history={(data?.history ?? []).filter((h) => h.version === selected)} />}
            {running && <NewBatchDialog recipeId={id} onClose={() => setRunning(false)} onCreated={(b) => navigate(`/batches/${b.id}`)} />}
        </div>
    );
}

interface VersionProps {
    recipeId: number;
    version: number;
    canEdit: boolean;
    versions: VersionInfo[];
    /** A draft or a review is under way: only one at a time. */
    openVersion: boolean;
    onVersion: (v: number) => void;
    history: HistoryEntry[];
}

function VersionView(props: VersionProps) {
    const { t } = useTranslation();
    const { recipeId, version } = props;
    const { data: v, isLoading, error, refetch } = useQuery({ queryKey: ['batch-version', recipeId, version], queryFn: () => batchApi.version(recipeId, version) });
    return (
        <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')} skeleton="form">
            {v && <VersionBody key={`${v.id}-${v.status}`} v={v} {...props} />}
        </QueryState>
    );
}

function VersionBody({ v, recipeId, version, canEdit, versions, openVersion, onVersion, history }: VersionProps & { v: Version }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: classes = [] } = useQuery({ queryKey: ['batch-classes'], queryFn: batchApi.classes });
    const [draft, setDraft] = useState<{ procedure: Procedure; batch_size: number; uom: string; notes: string }>(
        { procedure: v.procedure, batch_size: v.batch_size, uom: v.uom, notes: v.notes });
    const [acting, setActing] = useState<VersionAction | null>(null);
    const [comment, setComment] = useState('');
    const editable = canEdit && v.status === 'draft';
    const dirty = !!(JSON.stringify({ p: draft.procedure, s: draft.batch_size, u: draft.uom, n: draft.notes }) !==
        JSON.stringify({ p: v.procedure, s: v.batch_size, u: v.uom, n: v.notes }));
    const refresh = (nv?: Version) => {
        if (nv) qc.setQueryData(['batch-version', recipeId, nv.version], nv);
        qc.invalidateQueries({ queryKey: ['batch-recipe', recipeId] });
        qc.invalidateQueries({ queryKey: ['batch-recipes'] });
    };
    const save = useMutation({
        mutationFn: () => batchApi.saveVersion(recipeId, version, draft),
        onSuccess: (nv) => { refresh(nv); showApiSuccess(nv.problems.length ? t('batch.recipes.saved_problems', { count: nv.problems.length }) : t('batch.recipes.saved')); },
        onError: (e) => showApiError(e, t('batch.recipes.save_failed')),
    });
    const act = useMutation({
        mutationFn: (a: VersionAction) => batchApi.versionAction(recipeId, version, a, comment.trim()),
        onSuccess: (nv, a) => { setActing(null); setComment(''); refresh(nv); showApiSuccess(t(`batch.recipes.done.${a}`, { v: nv.version })); },
        onError: (e) => showApiError(e, t('batch.recipes.action_failed')),
    });
    const newVersion = useMutation({
        mutationFn: () => batchApi.newVersion(recipeId, version),
        onSuccess: (nv) => { refresh(nv); onVersion(nv.version); },
        onError: (e) => showApiError(e, t('batch.recipes.action_failed')),
    });
    // A number that cannot be read is marked in its field, and maybe in another tab.
    const wrong = unreadable(draft);
    const blockerLeave = dirty;
    useEffect(() => {
        if (!blockerLeave) return;
        const h = (e: BeforeUnloadEvent) => { e.preventDefault(); };
        window.addEventListener('beforeunload', h);
        return () => window.removeEventListener('beforeunload', h);
    }, [blockerLeave]);
    const main: VersionAction | undefined = !canEdit ? undefined : v.status === 'draft' ? 'submit' : v.status === 'review' ? 'approve' : undefined;
    const p = draft.procedure;
    const phases = p.unit_procedures.flatMap((u) => u.operations.flatMap((o) => o.phases.map((x) => ({ key: x.key, name: x.name }))));
    return (
        <div className="space-y-6">
            {/* The version is the document under control: which one, in what state, who did what, and the next step. */}
            <section className="flex flex-wrap items-center justify-between gap-x-6 gap-y-4 rounded-lg border bg-card p-4" aria-label={t('batch.recipes.versions')}>
                <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2">
                    <NativeSelect className="font-medium max-sm:w-full" value={version} aria-label={t('batch.recipes.versions')} onChange={(e) => onVersion(Number(e.target.value))}>
                        {versions.map((x) => <option key={x.id} value={x.version}>{t('batch.recipes.version_n', { v: x.version })}{x.version !== version && ` (${t(`batch.version_status.${x.status}`).toLocaleLowerCase()})`}</option>)}
                    </NativeSelect>
                    <VersionBadge status={v.status} />
                    <div className="text-sm">
                        {v.approved_by && <p>{t('batch.recipes.approved_by', { who: v.approved_by, at: fmtWhen(v.approved_at) })}</p>}
                        <p className="text-muted-foreground">{t('batch.recipes.by', { who: v.created_by, at: fmtWhen(v.updated_at) })}</p>
                    </div>
                </div>
                <div className="flex flex-wrap items-center gap-2 max-sm:w-full">
                    {v.status === 'review' && canEdit && <Button variant="outline" disabled={dirty || act.isPending} onClick={() => setActing('reject')}>{t('batch.recipes.action.reject')}</Button>}
                    {editable && <Button variant={dirty ? 'default' : 'outline'} onClick={() => save.mutate()} disabled={!dirty || wrong || save.isPending}>{t('batch.recipes.save')}</Button>}
                    {main && (
                        <Button variant={dirty ? 'outline' : 'default'} disabled={dirty || act.isPending} title={dirty ? t('batch.recipes.save_first') : undefined}
                            onClick={() => setActing(main)}>{t(`batch.recipes.action.${main}`)}</Button>
                    )}
                    {canEdit && !openVersion && (v.status === 'approved' || v.status === 'obsolete') && (
                        <Button variant="outline" onClick={() => newVersion.mutate()} disabled={newVersion.isPending}>{t('batch.recipes.new_version')}</Button>
                    )}
                    <MoreActions label={t('batch.recipes.version_actions')} actions={[canEdit && v.status === 'approved' && {
                        id: 'obsolete', label: t('batch.recipes.action.obsolete'), icon: Archive, onSelect: () => setActing('obsolete'),
                    }]} />
                </div>
            </section>
            {wrong && <p role="alert" className="text-sm font-medium text-status-critical">{t('tags.problem.bad_number')}</p>}
            {v.problems.length > 0 && (
                <Alert variant="warning">
                    <AlertTriangle aria-hidden />
                    <AlertTitle>{t('batch.recipes.problems', { count: v.problems.length })}</AlertTitle>
                    <AlertDescription className="mt-1"><ul className="list-inside list-disc space-y-0.5">{v.problems.slice(0, 20).map((x, i) => <li key={i}>{problemText(t, x)}</li>)}</ul></AlertDescription>
                </Alert>
            )}
            {v.status === 'draft' && !canEdit && <p className="text-sm text-muted-foreground">{t('batch.recipes.read_only')}</p>}
            <Tabs defaultValue="procedure">
                <TabsList>
                    <TabsTrigger value="procedure">{t('batch.tab.procedure')}</TabsTrigger>
                    <TabsTrigger value="formula">{t('batch.tab.formula')} ({p.formula.length})</TabsTrigger>
                    <TabsTrigger value="materials">{t('batch.tab.materials')} ({p.materials.length})</TabsTrigger>
                    <TabsTrigger value="compare">{t('batch.recipes.compare')}</TabsTrigger>
                    <TabsTrigger value="history">{t('batch.recipes.history')}</TabsTrigger>
                </TabsList>
                <TabsContent value="procedure" className="space-y-4">
                    {editable ? (
                        <>
                            <div className="grid gap-4 max-sm:grid-cols-[minmax(0,1fr)_6rem] sm:grid-cols-[10rem_6rem_minmax(0,1fr)]">
                                <Field label={t('batch.recipes.batch_size')}><NumInput value={draft.batch_size} onChange={(n) => setDraft({ ...draft, batch_size: n ?? 0 })} /></Field>
                                <Field label={t('batch.unit_of_measure')}><Input value={draft.uom} onChange={(e) => setDraft({ ...draft, uom: e.target.value })} /></Field>
                                <Field label={t('batch.recipes.notes')} className="max-sm:col-span-2"><Input value={draft.notes} onChange={(e) => setDraft({ ...draft, notes: e.target.value })} placeholder={t('batch.recipes.notes_hint')} /></Field>
                            </div>
                            <ProcedureEditor value={p} classes={classes} onChange={(x) => setDraft({ ...draft, procedure: x })} />
                        </>
                    ) : (
                        <>
                            <dl className="flex flex-wrap gap-x-10 gap-y-2 text-sm">
                                <div className="flex gap-2"><dt className="text-muted-foreground">{t('batch.recipes.batch_size')}</dt><dd className="font-medium">{fmtNum(v.batch_size, 3)} {v.uom}</dd></div>
                                {v.notes && <div className="flex min-w-0 gap-2"><dt className="shrink-0 text-muted-foreground">{t('batch.recipes.notes')}</dt><dd className="min-w-0">{v.notes}</dd></div>}
                            </dl>
                            <ProcedureDocument value={p} classes={classes} />
                        </>
                    )}
                </TabsContent>
                <TabsContent value="formula" className="space-y-3">
                    <p className="text-sm text-muted-foreground">{t('batch.recipes.formula_help')}</p>
                    {editable ? <FormulaEditor value={p.formula} onChange={(f) => setDraft({ ...draft, procedure: { ...p, formula: f } })} /> : <FormulaSheet value={p.formula} />}
                </TabsContent>
                <TabsContent value="materials" className="space-y-3">
                    <p className="text-sm text-muted-foreground">{t('batch.recipes.materials_help', { size: `${fmtNum(draft.batch_size, 3)} ${draft.uom}` })}</p>
                    {editable ? <MaterialsEditor value={p.materials} phases={phases} onChange={(m) => setDraft({ ...draft, procedure: { ...p, materials: m } })} />
                        : <MaterialsSheet value={p.materials} phaseName={(k) => phases.find((x) => x.key === k)?.name ?? k} />}
                </TabsContent>
                <TabsContent value="compare"><Compare recipeId={recipeId} versions={versions.map((x) => x.version)} current={version} /></TabsContent>
                <TabsContent value="history" className="space-y-3">
                    <ol className="divide-y rounded-lg border bg-card">
                        {history.map((h) => (
                            <li key={h.id} className="grid gap-x-4 gap-y-0.5 px-4 py-2.5 text-sm sm:grid-cols-[10rem_minmax(0,1fr)_12rem]">
                                <p className="font-medium">{t(`batch.recipes.history_action.${h.action}`, h.action)}</p>
                                <p className="min-w-0 break-words text-muted-foreground max-sm:empty:hidden">{[serverText(t, h.comment ?? ''), h.signature_id && t('batch.recipes.signed')].filter(Boolean).join(', ')}</p>
                                <p className="text-xs text-muted-foreground sm:text-right">{t('batch.recipes.who_when', { who: h.by, at: fmtWhen(h.at) })}</p>
                            </li>
                        ))}
                    </ol>
                    <p className="text-xs text-muted-foreground">{t('batch.recipes.content_hash')} <span className="break-all font-mono">{v.content_hash}</span></p>
                </TabsContent>
            </Tabs>
            <Dialog open={!!acting} onOpenChange={(o) => { if (!o) setActing(null); }}>
                <DialogContent className="sm:max-w-md">
                    <DialogHeader>
                        <DialogTitle>{acting && t('batch.recipes.action_title', { action: t(`batch.recipes.action.${acting}`), v: v.version })}</DialogTitle>
                        <DialogDescription>{acting && t(`batch.recipes.action_help.${acting}`)}</DialogDescription>
                    </DialogHeader>
                    <Field label={t('batch.comment')} optional={acting !== 'reject'}><Textarea rows={2} value={comment} onChange={(e) => setComment(e.target.value)} /></Field>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setActing(null)}>{t('common.cancel')}</Button>
                        <Button disabled={act.isPending || (acting === 'reject' && !comment.trim())} onClick={() => acting && act.mutate(acting)}>{acting && t(`batch.recipes.action.${acting}`)}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function Compare({ recipeId, versions, current }: { recipeId: number; versions: number[]; current: number }) {
    const { t } = useTranslation();
    const others = versions.filter((v) => v !== current);
    const [a, setA] = useState<number>(others[0] ?? current);
    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['batch-compare', recipeId, a, current],
        queryFn: () => batchApi.compare(recipeId, a, current),
        enabled: a !== current,
    });
    if (others.length === 0) return <div className="rounded-lg border bg-card"><EmptyState icon={GitCompare} title={t('batch.recipes.compare_none')} description={t('batch.recipes.compare_none_hint')} /></div>;
    const groups = groupChanges(data?.changes ?? []);
    return (
        <div className="space-y-4">
            <Field label={t('batch.recipes.compare_from')} className="w-56">
                <NativeSelect className="w-full" value={a} onChange={(e) => setA(Number(e.target.value))}>
                    {others.map((v) => <option key={v} value={v}>{t('batch.recipes.version_n', { v })}</option>)}
                </NativeSelect>
            </Field>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')}>
                {data && (data.changes.length === 0 ? <p className="text-sm text-muted-foreground">{t('batch.recipes.no_changes')}</p> : (
                    Object.entries(groups).map(([g, list]) => (
                        <section key={g} className="space-y-2">
                            <h3 className="text-sm font-semibold">{t(`batch.recipes.change_group.${g}`, g)}</h3>
                            <div className={BOX}>
                                <Table className="sm:table-fixed">
                                    <TableHeader><TableRow>
                                        <TableHead className="w-28">{t('batch.recipes.change_what')}</TableHead><TableHead>{t('batch.recipes.change_where')}</TableHead>
                                        <TableHead>{t('batch.recipes.version_n', { v: a })}</TableHead><TableHead>{t('batch.recipes.version_n', { v: current })}</TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>
                                        {list.map((c, i) => (
                                            <TableRow key={i}>
                                                <TableCell>{t(`batch.recipes.change.${c.kind}`)}</TableCell>
                                                <TableCell className="break-all font-mono text-xs">{c.path.replace(/^procedure\.(formula|materials|unit_procedures)\./, '').replace(/\.(operations|phases)\./g, '.')}</TableCell>
                                                <TableCell className="break-words text-muted-foreground">{c.kind === 'added' ? '–' : changeValue(c.from)}</TableCell>
                                                <TableCell className="break-words font-medium">{c.kind === 'removed' ? '–' : changeValue(c.to)}</TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                        </section>
                    ))
                ))}
            </QueryState>
        </div>
    );
}

export default BatchRecipesPage;
