import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, BookOpenCheck, CopyPlus, FlaskConical, GitCompare, History, Plus, Save, Search, Trash2, Wrench } from '@/components/icons';

import { batchApi, type Procedure, type Version, type VersionAction, type VersionStatus } from '@/api/batch';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { allPhaseKeys, changeValue, groupChanges } from '@/lib/batch';
import { fmtTime } from '@/lib/mesFormat';
import { confirmAction } from '@/lib/confirm';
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
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { FormulaEditor, MaterialsEditor, ProcedureEditor } from '@/components/batch/RecipeEditor';
import { useCan } from '@/components/batch/useCan';
import { NewBatchDialog } from '@/pages/BatchesPage';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

const VERSION_TONE: Record<VersionStatus, StatusTone> = { draft: 'neutral', review: 'warning', approved: 'good', obsolete: 'neutral' };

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
    const [form, setForm] = useState({ code: '', name: '', product: '', batch_size: '100', uom: 'kg' });
    const { data = [], isLoading, error, refetch } = useQuery({ queryKey: ['batch-recipes', q], queryFn: () => batchApi.recipes(q) });
    const create = useMutation({
        mutationFn: () => batchApi.createRecipe({ ...form, batch_size: Number(form.batch_size) || 1 }),
        onSuccess: (r) => {
            qc.invalidateQueries({ queryKey: ['batch-recipes'] });
            showApiSuccess(t('batch.recipes.created', { code: r.recipe.code }));
            navigate(`/batch-recipes/${r.recipe.id}`);
        },
        onError: (e) => showApiError(e, t('batch.recipes.create_failed')),
    });
    return (
        <div className="space-y-4">
            <PageHeader title={t('batch.recipes.title')} icon={BookOpenCheck} description={t('batch.recipes.description')}
                actions={canEdit && <Button onClick={() => setOpen(true)}><Plus className="mr-2 size-4" />{t('batch.recipes.new')}</Button>}
                secondaryActions={<Button variant="outline" asChild><Link to="/batch-equipment"><Wrench className="mr-2 size-4" />{t('batch.equipment.title')}</Link></Button>} />
            <div className="relative w-full sm:w-72">
                <Search className="absolute left-2.5 top-2.5 size-4 text-muted-foreground" aria-hidden />
                <Input className="pl-8" placeholder={t('batch.recipes.search')} value={q} onChange={(e) => setQ(e.target.value)} aria-label={t('batch.recipes.search')} />
            </div>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')}>
                {data.length === 0 ? (
                    <EmptyState icon={BookOpenCheck} title={t('batch.recipes.empty')} description={t('batch.recipes.empty_hint')}
                        action={canEdit ? <Button onClick={() => setOpen(true)}><Plus className="mr-2 size-4" />{t('batch.recipes.new')}</Button> : undefined} />
                ) : (
                    <div className="overflow-x-auto rounded-lg border">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('batch.code')}</TableHead><TableHead>{t('batch.recipes.name')}</TableHead>
                                <TableHead className="hidden sm:table-cell">{t('batch.recipes.product')}</TableHead>
                                <TableHead>{t('batch.recipes.approved')}</TableHead><TableHead>{t('batch.recipes.latest')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {data.map((r) => (
                                    <TableRow key={r.id} className="cursor-pointer" onClick={() => navigate(`/batch-recipes/${r.id}`)}>
                                        <TableCell className="font-medium"><Link to={`/batch-recipes/${r.id}`} onClick={(e) => e.stopPropagation()}>{r.code}</Link></TableCell>
                                        <TableCell>{r.name}</TableCell>
                                        <TableCell className="hidden sm:table-cell">{r.product}</TableCell>
                                        <TableCell>{r.approved ? <span>v{r.approved.version} <span className="text-xs text-muted-foreground">{r.approved.approved_by}</span></span> : '—'}</TableCell>
                                        <TableCell>{r.latest && <span className="flex items-center gap-2">v{r.latest.version} <VersionBadge status={r.latest.status} /></span>}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="sm:max-w-lg">
                    <DialogHeader><DialogTitle>{t('batch.recipes.new')}</DialogTitle><DialogDescription>{t('batch.recipes.new_help')}</DialogDescription></DialogHeader>
                    <div className="grid gap-3 sm:grid-cols-2">
                        <Field label={t('batch.code')}><Input value={form.code} onChange={(e) => setForm({ ...form, code: e.target.value })} /></Field>
                        <Field label={t('batch.recipes.name')}><Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
                        <Field label={t('batch.recipes.product')}><Input value={form.product} onChange={(e) => setForm({ ...form, product: e.target.value })} placeholder={t('batch.recipes.product_hint')} /></Field>
                        <div className="grid grid-cols-2 gap-2">
                            <Field label={t('batch.recipes.batch_size')}><Input inputMode="decimal" value={form.batch_size} onChange={(e) => setForm({ ...form, batch_size: e.target.value })} /></Field>
                            <Field label={t('batch.unit_of_measure')}><Input value={form.uom} onChange={(e) => setForm({ ...form, uom: e.target.value })} /></Field>
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
                        <Button disabled={!form.code.trim() || !form.name.trim() || create.isPending} onClick={() => create.mutate()}>{t('common.create')}</Button>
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
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['batch-recipe', id], queryFn: () => batchApi.recipe(id) });
    const recipe = data?.recipe;
    const versions = recipe?.versions ?? [];
    const selected = Number(params.get('v')) || recipe?.latest?.version || 0;
    const [running, setRunning] = useState(false);
    const del = useMutation({
        mutationFn: () => batchApi.deleteRecipe(id),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['batch-recipes'] }); navigate('/batch-recipes'); },
        onError: (e) => showApiError(e, t('batch.recipes.delete_failed')),
    });
    return (
        <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')} skeleton="cards">
            {recipe && (
                <div className="space-y-4">
                    <PageHeader title={`${recipe.code} — ${recipe.name}`} icon={BookOpenCheck}
                        breadcrumbs={[{ label: t('batch.recipes.title'), to: '/batch-recipes' }, { label: recipe.code }]}
                        description={recipe.product ? `${t('batch.recipes.product')}: ${recipe.product}` : recipe.description}
                        actions={recipe.approved && canRun && <Button onClick={() => setRunning(true)}><FlaskConical className="mr-2 size-4" />{t('batch.new')}</Button>}
                        secondaryActions={canEdit && !recipe.approved && versions.every((v) => v.status !== 'obsolete') && (
                            <Button variant="outline" onClick={async () => {
                                if (await confirmAction({ title: t('batch.recipes.delete_title', { code: recipe.code }), destructive: true })) del.mutate();
                            }}><Trash2 className="mr-2 size-4" />{t('common.delete')}</Button>
                        )} />
                    <div className="flex flex-wrap items-center gap-2" role="tablist" aria-label={t('batch.recipes.versions')}>
                        {versions.map((v) => (
                            <button key={v.id} type="button" role="tab" aria-selected={v.version === selected}
                                className={cn('flex items-center gap-2 rounded-lg border px-3 py-1.5 text-sm', v.version === selected ? 'border-primary bg-primary/5 font-medium' : 'hover:bg-muted')}
                                onClick={() => setParams({ v: String(v.version) })}>
                                v{v.version} <VersionBadge status={v.status} />
                            </button>
                        ))}
                    </div>
                    {selected > 0 && <VersionView recipeId={id} version={selected} canEdit={canEdit} versions={versions.map((v) => v.version)}
                        openVersion={versions.some((v) => v.status === 'draft' || v.status === 'review')}
                        onNewVersion={(v) => setParams({ v: String(v) })} history={(data?.history ?? []).filter((h) => h.version === selected)} />}
                    {running && <NewBatchDialog recipeId={id} onClose={() => setRunning(false)} onCreated={(b) => navigate(`/batches/${b.id}`)} />}
                </div>
            )}
        </QueryState>
    );
}

function VersionView({ recipeId, version, canEdit, versions, openVersion, onNewVersion, history }: {
    recipeId: number; version: number; canEdit: boolean; versions: number[]; openVersion: boolean; onNewVersion: (v: number) => void;
    history: { id: number; action: string; from: string; to: string; comment?: string; by: string; at: string; signature_id?: number }[];
}) {
    const { t } = useTranslation();
    const { data: v, isLoading, error, refetch } = useQuery({ queryKey: ['batch-version', recipeId, version], queryFn: () => batchApi.version(recipeId, version) });
    return (
        <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')} skeleton="form">
            {v && <VersionBody key={`${v.id}-${v.status}`} v={v} recipeId={recipeId} version={version} canEdit={canEdit} versions={versions}
                openVersion={openVersion} onNewVersion={onNewVersion} history={history} />}
        </QueryState>
    );
}

function VersionBody({ v, recipeId, version, canEdit, versions, openVersion, onNewVersion, history }: {
    v: Version; recipeId: number; version: number; canEdit: boolean; versions: number[]; openVersion: boolean; onNewVersion: (v: number) => void;
    history: { id: number; action: string; from: string; to: string; comment?: string; by: string; at: string; signature_id?: number }[];
}) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: classes = [] } = useQuery({ queryKey: ['batch-classes'], queryFn: batchApi.classes });
    const [draft, setDraft] = useState<{ procedure: Procedure; batch_size: number; uom: string; notes: string }>(
        { procedure: v.procedure, batch_size: v.batch_size, uom: v.uom, notes: v.notes });
    const [acting, setActing] = useState<VersionAction | null>(null);
    const [comment, setComment] = useState('');
    const editable = canEdit && v?.status === 'draft';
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
        onSuccess: (nv) => { refresh(nv); onNewVersion(nv.version); },
        onError: (e) => showApiError(e, t('batch.recipes.action_failed')),
    });
    const blockerLeave = dirty;
    useEffect(() => {
        if (!blockerLeave) return;
        const h = (e: BeforeUnloadEvent) => { e.preventDefault(); };
        window.addEventListener('beforeunload', h);
        return () => window.removeEventListener('beforeunload', h);
    }, [blockerLeave]);
    const actions: VersionAction[] = !canEdit ? [] : v.status === 'draft' ? ['submit'] : v.status === 'review' ? ['approve', 'reject'] : v.status === 'approved' ? ['obsolete'] : [];
    return (
                <div className="space-y-4">
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3">
                        <div className="text-sm">
                            <span className="font-medium">v{v.version}</span> <VersionBadge status={v.status} />
                            <span className="ml-2 text-muted-foreground">{t('batch.recipes.by', { who: v.created_by, at: fmtTime(v.updated_at) })}</span>
                            {v.approved_by && <span className="ml-2 text-status-good">{t('batch.recipes.approved_by', { who: v.approved_by, at: fmtTime(v.approved_at) })}</span>}
                            <div className="truncate font-mono text-xs text-muted-foreground" title={v.content_hash}>sha256 {v.content_hash}</div>
                        </div>
                        <div className="flex flex-wrap gap-2">
                            {editable && <Button onClick={() => save.mutate()} disabled={!dirty || save.isPending}><Save className="mr-2 size-4" />{t('common.save')}</Button>}
                            {actions.map((a) => (
                                <Button key={a} variant={a === 'approve' || a === 'submit' ? 'default' : 'outline'} disabled={dirty || act.isPending}
                                    title={dirty ? t('batch.recipes.save_first') : undefined} onClick={() => setActing(a)}>{t(`batch.recipes.action.${a}`)}</Button>
                            ))}
                            {canEdit && !openVersion && (v.status === 'approved' || v.status === 'obsolete') && (
                                <Button variant="outline" onClick={() => newVersion.mutate()} disabled={newVersion.isPending}><CopyPlus className="mr-2 size-4" />{t('batch.recipes.new_version')}</Button>
                            )}
                        </div>
                    </div>
                    {v.problems.length > 0 && (
                        <div className="rounded-lg border border-status-warning/60 bg-status-warning/10 p-3 text-sm" role="status">
                            <div className="mb-1 flex items-center gap-2 font-medium"><AlertTriangle className="size-4 text-status-warning" />{t('batch.recipes.problems', { count: v.problems.length })}</div>
                            <ul className="list-inside list-disc space-y-0.5 text-xs">{v.problems.slice(0, 20).map((p, i) => <li key={i}>{p}</li>)}</ul>
                        </div>
                    )}
                    {!editable && v.status === 'draft' && !canEdit && <p className="text-sm text-muted-foreground">{t('batch.recipes.read_only')}</p>}
                    <Tabs defaultValue="procedure">
                        <TabsList>
                            <TabsTrigger value="procedure">{t('batch.tab.procedure')}</TabsTrigger>
                            <TabsTrigger value="formula">{t('batch.tab.formula')} ({draft.procedure.formula.length})</TabsTrigger>
                            <TabsTrigger value="materials">{t('batch.tab.materials')} ({draft.procedure.materials.length})</TabsTrigger>
                            <TabsTrigger value="compare"><GitCompare className="mr-1 size-4" />{t('batch.recipes.compare')}</TabsTrigger>
                            <TabsTrigger value="history"><History className="mr-1 size-4" />{t('batch.recipes.history')}</TabsTrigger>
                        </TabsList>
                        <TabsContent value="procedure" className="space-y-3 pt-3">
                            <fieldset disabled={!editable} className="grid gap-3 sm:grid-cols-[10rem_8rem_1fr]">
                                <Field label={t('batch.recipes.batch_size')}><Input inputMode="decimal" value={draft.batch_size} onChange={(e) => setDraft({ ...draft, batch_size: Number(e.target.value) || 0 })} /></Field>
                                <Field label={t('batch.unit_of_measure')}><Input value={draft.uom} onChange={(e) => setDraft({ ...draft, uom: e.target.value })} /></Field>
                                <Field label={t('batch.recipes.notes')}><Textarea rows={1} value={draft.notes} onChange={(e) => setDraft({ ...draft, notes: e.target.value })} placeholder={t('batch.recipes.notes_hint')} /></Field>
                            </fieldset>
                            <ProcedureEditor value={draft.procedure} classes={classes} readOnly={!editable} onChange={(p) => setDraft({ ...draft, procedure: p })} />
                        </TabsContent>
                        <TabsContent value="formula" className="pt-3">
                            <p className="mb-2 text-sm text-muted-foreground">{t('batch.recipes.formula_help')}</p>
                            <FormulaEditor value={draft.procedure.formula} readOnly={!editable} onChange={(f) => setDraft({ ...draft, procedure: { ...draft.procedure, formula: f } })} />
                        </TabsContent>
                        <TabsContent value="materials" className="pt-3">
                            <p className="mb-2 text-sm text-muted-foreground">{t('batch.recipes.materials_help')}</p>
                            <MaterialsEditor value={draft.procedure.materials} phaseKeys={allPhaseKeys(draft.procedure)} readOnly={!editable}
                                onChange={(m) => setDraft({ ...draft, procedure: { ...draft.procedure, materials: m } })} />
                        </TabsContent>
                        <TabsContent value="compare" className="pt-3"><Compare recipeId={recipeId} versions={versions} current={version} /></TabsContent>
                        <TabsContent value="history" className="pt-3">
                            <ol className="space-y-1">
                                {history.map((h) => (
                                    <li key={h.id} className="rounded-md border px-3 py-2 text-sm">
                                        <span className="font-medium">{t(`batch.recipes.history_action.${h.action}`, h.action)}</span>
                                        <span className="text-muted-foreground"> · {h.from || '—'} → {h.to} · {h.by} · {fmtTime(h.at)}</span>
                                        {h.signature_id && <ToneBadge tone="good" className="ml-2">{t('batch.signed')}</ToneBadge>}
                                        {h.comment && <div className="text-xs">{h.comment}</div>}
                                    </li>
                                ))}
                            </ol>
                        </TabsContent>
                    </Tabs>
                    <Dialog open={!!acting} onOpenChange={(o) => { if (!o) setActing(null); }}>
                        <DialogContent className="sm:max-w-md">
                            <DialogHeader>
                                <DialogTitle>{acting && t(`batch.recipes.action.${acting}`)} — v{v.version}</DialogTitle>
                                <DialogDescription>{acting && t(`batch.recipes.action_help.${acting}`)}</DialogDescription>
                            </DialogHeader>
                            <Field label={t('batch.comment')}><Textarea rows={2} value={comment} onChange={(e) => setComment(e.target.value)} /></Field>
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
    const { data, isLoading, error } = useQuery({
        queryKey: ['batch-compare', recipeId, a, current],
        queryFn: () => batchApi.compare(recipeId, a, current),
        enabled: a !== current,
    });
    if (others.length === 0) return <EmptyState icon={GitCompare} title={t('batch.recipes.compare_none')} />;
    const groups = groupChanges(data?.changes ?? []);
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2 text-sm">
                {t('batch.recipes.compare_from')}
                <NativeSelect className="w-28" value={a} onChange={(e) => setA(Number(e.target.value))} aria-label={t('batch.recipes.compare_from')}>
                    {others.map((v) => <option key={v} value={v}>v{v}</option>)}
                </NativeSelect>
                {t('batch.recipes.compare_to', { v: current })}
            </div>
            <QueryState isLoading={isLoading} error={error} errorTitle={t('batch.load_failed')}>
                {data && (data.changes.length === 0 ? <p className="text-sm text-muted-foreground">{t('batch.recipes.no_changes')}</p> : (
                    <div className="space-y-3">
                        {Object.entries(groups).map(([g, list]) => (
                            <div key={g} className="rounded-lg border">
                                <div className="border-b bg-muted/40 px-3 py-1.5 text-sm font-medium">{t(`batch.recipes.change_group.${g}`, g)}</div>
                                <ul className="divide-y text-sm">
                                    {list.map((c, i) => (
                                        <li key={i} className="grid gap-1 px-3 py-1.5 sm:grid-cols-[6rem_1fr_1fr]">
                                            <span className={cn('text-xs font-medium', c.kind === 'added' ? 'text-status-good' : c.kind === 'removed' ? 'text-status-critical' : 'text-status-warning')}>
                                                {t(`batch.recipes.change.${c.kind}`)}</span>
                                            <span className="break-all font-mono text-xs">{c.path.replace(/^procedure\./, '')}</span>
                                            <span className="text-xs">{c.kind === 'changed' ? `${changeValue(c.from)} → ${changeValue(c.to)}` : changeValue(c.kind === 'added' ? c.to : c.from)}</span>
                                        </li>
                                    ))}
                                </ul>
                            </div>
                        ))}
                    </div>
                ))}
            </QueryState>
        </div>
    );
}

export default BatchRecipesPage;
