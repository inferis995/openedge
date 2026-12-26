import { useMemo, useState } from 'react';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, CheckCircle2, ChefHat, History as HistoryIcon, Pencil, PenLine, Plus, Trash2 } from '@/components/icons';

import { recipesApi, Recipe, RecipeRun, LoadResult } from '@/api/recipes';
import { complianceApi } from '@/api/compliance';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { tagsApi } from '@/api/tags';
import { TagWithHierarchy } from '@/types/trend';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import type { StatusTone } from '@/lib/status';

import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { SearchInput } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { StatusBadge } from '@/components/ui/status-badge';
import {
    Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table';
import {
    Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter,
} from '@/components/ui/dialog';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { confirmAction } from '@/lib/confirm';
import i18n from '@/i18n';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';

const when = (iso: string) => new Date(iso).toLocaleString(i18n.language, { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' });

const RUN_TONE: Record<string, StatusTone> = { success: 'good', partial: 'warning', failed: 'critical', pending: 'info' };

interface ValueRow { tag_id: number; value: string; }

const RecipesPage = () => {
    const { t: tr } = useTranslation();
    const queryClient = useQueryClient();
    const { isAdmin } = useAuthStore();
    // Electronic signatures (Compliance pack): a recipe can be released —
    // approved with a signature — and its load may need one too (the API
    // client asks for it).
    const orgModules = useOrgModules(useNavigationStore((s) => s.selectedOrgId));
    const esign = !orgModules || orgModules.has('esignature');
    const release = useMutation({
        mutationFn: (id: number) => complianceApi.approve('recipe', String(id)),
        onSuccess: () => showApiSuccess(tr('compliance.signatures.recipe_released')),
        onError: (e) => showApiError(e, tr('compliance.signatures.recipe_release_failed')),
    });

    const { data: recipes = [], isLoading, error: listError, refetch: refetchList } = useQuery({
        queryKey: ['recipes'],
        queryFn: recipesApi.getAll,
    });
    const { data: hierarchy } = useQuery({
        queryKey: ['tags-with-hierarchy'],
        queryFn: tagsApi.getAllWithHierarchy,
        staleTime: 60_000,
    });
    const tagsById = useMemo<Record<number, TagWithHierarchy>>(() => {
        const m: Record<number, TagWithHierarchy> = {};
        (hierarchy ?? []).forEach((t) => { m[t.id] = t; });
        return m;
    }, [hierarchy]);

    // Editor state. editingId === null → create; number → update.
    const [editorOpen, setEditorOpen] = useState(false);
    const [editingId, setEditingId] = useState<number | null>(null);
    const [name, setName] = useState('');
    const [description, setDescription] = useState('');
    const [values, setValues] = useState<ValueRow[]>([]);
    const [filter, setFilter] = useState('');

    const openCreate = () => {
        setEditingId(null);
        setName(''); setDescription(''); setValues([]);
        setFilter('');
        setEditorOpen(true);
    };
    const openEdit = async (r: Recipe) => {
        try {
            const full = await recipesApi.get(r.id);
            setEditingId(r.id);
            setName(full.name);
            setDescription(full.description ?? '');
            setValues((full.values ?? []).map((v) => ({ tag_id: v.tag_id, value: v.value })));
            setFilter('');
            setEditorOpen(true);
        } catch (e) { showApiError(e, tr('recipesPage.load_recipe_failed')); }
    };

    const saveMutation = useMutation({
        mutationFn: async () => {
            const payload = { name, description, values };
            if (editingId !== null) await recipesApi.update(editingId, payload);
            else await recipesApi.create(payload);
        },
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: ['recipes'] });
            showApiSuccess(tr('recipesPage.saved'));
            setEditorOpen(false);
        },
        onError: (e) => showApiError(e, tr('recipesPage.save_failed')),
    });

    const deleteMutation = useMutation({
        mutationFn: (id: number) => recipesApi.delete(id),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: ['recipes'] });
            showApiSuccess(tr('recipesPage.deleted'));
        },
        onError: (e) => showApiError(e, tr('recipesPage.delete_failed')),
    });

    const handleDelete = async (r: Recipe) => {
        if (await confirmAction({ title: i18n.t('ask.delete_named', { name: r.name }), description: i18n.t('ask.delete_recipe_desc'), destructive: true })) {
            deleteMutation.mutate(r.id);
        }
    };

    // ── Load flow (with confirmation + per-tag results) ──────────────────
    const [loadingRecipe, setLoadingRecipe] = useState<Recipe | null>(null);
    const [loadResult, setLoadResult] = useState<LoadResult | null>(null);
    const [loadInflight, setLoadInflight] = useState(false);

    const beginLoad = async (r: Recipe) => {
        try {
            const full = await recipesApi.get(r.id);
            setLoadingRecipe(full);
            setLoadResult(null);
        } catch (e) { showApiError(e, tr('recipesPage.load_recipe_failed')); }
    };
    const confirmLoad = async () => {
        if (!loadingRecipe) return;
        setLoadInflight(true);
        try {
            const res = await recipesApi.load(loadingRecipe.id);
            setLoadResult(res);
            const msg = tr('recipesPage.load_summary', { written: res.written, failed: res.failed });
            if (res.status === 'success') showApiSuccess(tr('recipes.load_success'), msg);
            else if (res.status === 'partial') showApiError(new Error(tr('recipesPage.partial_detail', { msg })), tr('recipes.load_partial'));
            else showApiError(new Error(msg), tr('recipes.load_failed'));
        } catch (e) { showApiError(e, tr('recipes.load_failed')); }
        finally { setLoadInflight(false); }
    };

    // ── Runs history (lazy per recipe) ───────────────────────────────────
    const [runsRecipe, setRunsRecipe] = useState<Recipe | null>(null);
    const [runs, setRuns] = useState<RecipeRun[]>([]);
    const [runsLoading, setRunsLoading] = useState(false);
    const [runsError, setRunsError] = useState<unknown>(null);
    const openRuns = async (r: Recipe) => {
        setRunsRecipe(r);
        setRuns([]);
        setRunsError(null);
        setRunsLoading(true);
        try {
            const rows = await recipesApi.runs(r.id);
            setRuns(rows);
        } catch (e) { setRunsError(e); }
        finally { setRunsLoading(false); }
    };

    // ── Tag picker helpers ───────────────────────────────────────────────
    const addedIds = useMemo(() => new Set(values.map((v) => v.tag_id)), [values]);
    const filteredTags = useMemo(() => {
        const q = filter.toLowerCase().trim();
        return (hierarchy ?? [])
            .filter((t) => !addedIds.has(t.id))
            .filter((t) => {
                if (!q) return true;
                return (
                    (t.alias ?? '').toLowerCase().includes(q) ||
                    t.code.toLowerCase().includes(q) ||
                    (t.gateway_name ?? '').toLowerCase().includes(q)
                );
            })
            .slice(0, 50); // cap so the picker stays responsive on large catalogs
    }, [hierarchy, filter, addedIds]);

    const addTag = (id: number) => setValues((v) => [...v, { tag_id: id, value: '' }]);
    const removeTag = (id: number) => setValues((v) => v.filter((r) => r.tag_id !== id));
    const updateValue = (id: number, value: string) =>
        setValues((v) => v.map((r) => (r.tag_id === id ? { ...r, value } : r)));

    const closeLoad = () => { setLoadingRecipe(null); setLoadResult(null); };
    /** A tag inside a dialog: its name, and under it which gateway writes it and the type of its value. */
    const tagCell = (id: number, fallback?: string, type?: string) => {
        const t = tagsById[id];
        const under = [t?.gateway_name, t?.data_type ?? type].filter(Boolean).join(', ');
        return (
            <span className="block min-w-0">
                <span className="block break-words font-medium leading-tight">{t?.alias ?? t?.code ?? fallback ?? tr('recipesPage.tag_n', { id })}</span>
                {under && <span className="block truncate text-xs text-muted-foreground">{under}</span>}
            </span>
        );
    };
    const shown = (v: unknown) => { const n = Number(v); return v !== '' && Number.isFinite(n) ? n.toLocaleString(i18n.language, { maximumFractionDigits: 6 }) : String(v); };
    const unitOf = (id: number) => tagsById[id]?.eu_unit;
    const newButton = isAdmin() ? <Button onClick={openCreate}><Plus size={16} /> {tr('recipes.new')}</Button> : undefined;

    return (
        <div className="space-y-6">
            <PageHeader title={tr('recipes.title')} description={tr('recipes.subtitle')} actions={recipes.length > 0 ? newButton : undefined} />

            {isLoading ? <PageSkeleton /> : listError ? (
                <ErrorState title={tr('recipesPage.load_failed')} error={listError} onRetry={() => void refetchList()} />
            ) : recipes.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={ChefHat} title={tr('empty.recipes_title')} description={tr('empty.recipes_desc')} action={newButton} />
                </div>
            ) : (
                <div className="rounded-lg border bg-card">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{tr('recipesPage.recipe')}</TableHead>
                                <TableHead className="text-right">{tr('recipes.value_count')}</TableHead>
                                <TableHead className="text-right">{tr('recipesPage.updated')}</TableHead>
                                <TableHead />
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {recipes.map((r) => {
                                const actions: RowAction[] = [
                                    { id: 'load', label: tr('recipesPage.load_action'), primary: true, disabled: r.value_count === 0, onSelect: () => void beginLoad(r) },
                                    { id: 'history', label: tr('recipesPage.runs_title'), icon: HistoryIcon, onSelect: () => void openRuns(r) },
                                ];
                                if (esign) actions.push({ id: 'release', label: tr('compliance.signatures.release_recipe'), icon: PenLine, onSelect: () => release.mutate(r.id) });
                                if (isAdmin()) {
                                    actions.push({ id: 'edit', label: tr('common.edit'), icon: Pencil, onSelect: () => void openEdit(r) });
                                    actions.push({ id: 'delete', label: tr('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => void handleDelete(r) });
                                }
                                return (
                                    <TableRow key={r.id}>
                                        <TableCell>
                                            <span className="block">
                                                <span className="font-medium">{r.name}</span>
                                                {r.description && <span className="block text-xs text-muted-foreground">{r.description}</span>}
                                            </span>
                                        </TableCell>
                                        <TableCell className="text-right">{r.value_count}</TableCell>
                                        <TableCell className="whitespace-nowrap text-right">{when(r.updated_at)}</TableCell>
                                        <TableCell className="text-right"><RowActions label={r.name} actions={actions} /></TableCell>
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                </div>
            )}

            {/* ── Editor ─────────────────────────────────────────────────── */}
            <Dialog open={editorOpen} onOpenChange={setEditorOpen}>
                <DialogContent className="max-w-4xl">
                    <DialogHeader>
                        <DialogTitle>{editingId !== null ? tr('recipesPage.edit_title') : tr('recipes.new')}</DialogTitle>
                        <DialogDescription>{tr('recipesPage.editor_desc')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-x-6 gap-y-5 md:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
                        <div className="grid gap-3 md:col-span-2 md:grid-cols-[minmax(0,3fr)_minmax(0,2fr)] md:gap-x-6">
                            <Field label={tr('common.name')} htmlFor="rec-name">
                                <Input id="rec-name" value={name} onChange={(e) => setName(e.target.value)} placeholder={tr('recipesPage.name_placeholder')} />
                            </Field>
                            <Field label={tr('recipesPage.description')} htmlFor="rec-desc" optional>
                                <Input id="rec-desc" value={description} onChange={(e) => setDescription(e.target.value)} placeholder={tr('recipesPage.description_placeholder')} />
                            </Field>
                        </div>
                        <section className="min-w-0 space-y-2">
                            <h3 className="font-semibold">{tr('recipesPage.values_title')}</h3>
                            <ul className="divide-y rounded-md border">
                                {values.length === 0 && <li className="px-3 py-6 text-center text-sm text-muted-foreground">{tr('recipesPage.no_values')}</li>}
                                {values.map((row) => {
                                    const label = tagsById[row.tag_id]?.alias ?? tr('recipesPage.tag_n', { id: row.tag_id });
                                    return (
                                        <li key={row.tag_id} className="flex items-center gap-2 py-1.5 pl-3 pr-1 text-sm">
                                            <span className="min-w-0 flex-1">{tagCell(row.tag_id)}</span>
                                            <Input className="w-20 text-right sm:w-28" value={row.value} aria-label={`${tr('recipesPage.value')}: ${label}`}
                                                onChange={(e) => updateValue(row.tag_id, e.target.value)} />
                                            <span className="w-12 shrink-0 truncate text-xs text-muted-foreground">{unitOf(row.tag_id)}</span>
                                            <IconButton icon={Trash2} className="text-muted-foreground" label={tr('recipesPage.remove_tag', { name: label })} onClick={() => removeTag(row.tag_id)} />
                                        </li>
                                    );
                                })}
                            </ul>
                        </section>
                        <section className="min-w-0 space-y-2">
                            <h3 className="font-semibold">{tr('recipesPage.add_tags')}</h3>
                            <SearchInput className="sm:w-full" placeholder={tr('recipesPage.filter_placeholder')} value={filter} onValueChange={setFilter} />
                            <ul className="max-h-72 divide-y overflow-y-auto rounded-md border">
                                {filteredTags.length === 0 && <li className="px-3 py-6 text-center text-sm text-muted-foreground">{tr('recipesPage.no_match')}</li>}
                                {filteredTags.map((t) => (
                                    <li key={t.id}>
                                        <button type="button" onClick={() => addTag(t.id)} title={tr('common.add')}
                                            className="flex min-h-10 w-full items-center gap-2 px-3 py-1 text-left text-sm hover:bg-accent focus-visible:-outline-offset-2">
                                            {tagCell(t.id)}
                                            <Plus size={16} className="ml-auto shrink-0 text-primary" aria-label={tr('common.add')} />
                                        </button>
                                    </li>
                                ))}
                            </ul>
                        </section>
                    </div>
                    <DialogFooter>
                        {!name && <p className="text-sm text-muted-foreground sm:mr-auto sm:self-center">{tr('recipesPage.name_missing')}</p>}
                        <Button variant="outline" onClick={() => setEditorOpen(false)}>{tr('common.cancel')}</Button>
                        <Button disabled={!name || saveMutation.isPending} onClick={() => saveMutation.mutate()}>
                            {saveMutation.isPending ? tr('recipesPage.saving') : tr('recipesPage.save')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            {/* ── Load confirmation ──────────────────────────────────────── */}
            <Dialog open={!!loadingRecipe} onOpenChange={(open) => { if (!open) closeLoad(); }}>
                <DialogContent className="max-w-xl">
                    <DialogHeader>
                        <DialogTitle>{tr('recipesPage.load_title', { name: loadingRecipe?.name ?? '' })}</DialogTitle>
                        <DialogDescription>
                            {loadResult ? tr('recipesPage.load_recorded') : `${tr('recipes.load_confirm', { count: loadingRecipe?.values?.length ?? 0 })} ${tr('recipesPage.load_audited')}`}
                        </DialogDescription>
                    </DialogHeader>
                    {loadResult && (
                        <Alert variant={loadResult.status === 'success' ? 'success' : loadResult.status === 'partial' ? 'warning' : 'destructive'}>
                            {loadResult.status === 'success' ? <CheckCircle2 aria-hidden /> : <AlertTriangle aria-hidden />}
                            <AlertDescription>{tr('recipesPage.load_summary', { written: loadResult.written, failed: loadResult.failed })}</AlertDescription>
                        </Alert>
                    )}
                    <ul className="divide-y rounded-md border">
                        {(loadingRecipe?.values ?? []).map((v) => {
                            const r = loadResult?.results.find((x) => x.tag_id === v.tag_id);
                            return (
                                <li key={v.tag_id} className="px-3 py-1.5 text-sm">
                                    <div className="flex items-center gap-3">
                                        <span className="min-w-0 flex-1">{tagCell(v.tag_id, v.tag_alias, v.data_type)}</span>
                                        <span className="text-right text-base font-semibold">{shown(v.value)}
                                            {unitOf(v.tag_id) && <span className="ml-1 text-sm font-normal text-muted-foreground">{unitOf(v.tag_id)}</span>}</span>
                                        {loadResult && (
                                            <span className="w-28 shrink-0 text-right">
                                                {r ? <StatusBadge tone={r.ok ? 'good' : 'critical'}>{r.ok ? tr('recipesPage.written') : tr('recipesPage.write_failed')}</StatusBadge> : '–'}
                                            </span>
                                        )}
                                    </div>
                                    {r && !r.ok && r.error && <p className="break-words text-xs text-status-critical">{r.error}</p>}
                                </li>
                            );
                        })}
                    </ul>
                    <DialogFooter>
                        {loadResult ? (
                            <Button onClick={closeLoad}>{tr('common.close')}</Button>
                        ) : (<>
                            <Button variant="outline" onClick={closeLoad} disabled={loadInflight}>{tr('common.cancel')}</Button>
                            <Button disabled={loadInflight} onClick={confirmLoad}>
                                {loadInflight ? tr('recipes.load_pending') : tr('recipesPage.confirm_load')}
                            </Button>
                        </>)}
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            {/* ── Runs history ───────────────────────────────────────────── */}
            <Dialog open={!!runsRecipe} onOpenChange={(open) => { if (!open) setRunsRecipe(null); }}>
                <DialogContent className="max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>{tr('recipesPage.runs_of', { name: runsRecipe?.name ?? '' })}</DialogTitle>
                        <DialogDescription>{tr('recipesPage.runs_desc')}</DialogDescription>
                    </DialogHeader>
                    {runsLoading ? <PageSkeleton rows={3} /> : runsError ? (
                        <ErrorState title={tr('recipesPage.history_failed')} error={runsError} onRetry={() => runsRecipe && void openRuns(runsRecipe)} />
                    ) : runs.length === 0 ? (
                        <p className="py-8 text-center text-sm text-muted-foreground">{tr('recipesPage.no_runs')}</p>
                    ) : (
                        <div>
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{tr('recipesPage.when')}</TableHead>
                                        <TableHead>{tr('recipesPage.result')}</TableHead>
                                        <TableHead>{tr('recipes.value_count')}</TableHead>
                                        <TableHead>{tr('recipesPage.triggered_by')}</TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {runs.map((r) => {
                                        const bad = (r.results ?? []).filter((x) => !x.ok);
                                        return (
                                            <TableRow key={r.id}>
                                                <TableCell className="whitespace-nowrap">{when(r.triggered_at)}</TableCell>
                                                <TableCell><StatusBadge tone={RUN_TONE[r.status] ?? 'neutral'}>{tr(`recipesPage.status_${r.status}`, { defaultValue: r.status })}</StatusBadge></TableCell>
                                                <TableCell>
                                                    <span className="block">
                                                        {tr('recipesPage.run_summary', { ok: (r.results ?? []).length - bad.length, total: (r.results ?? []).length })}
                                                        {bad.length > 0 && <span className="block text-xs text-status-critical">{tr('recipesPage.not_written', { tags: bad.map((x) => x.tag_alias).join(', ') })}</span>}
                                                    </span>
                                                </TableCell>
                                                <TableCell>{r.triggered_username || tr('recipesPage.system_user')}</TableCell>
                                            </TableRow>
                                        );
                                    })}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default RecipesPage;
