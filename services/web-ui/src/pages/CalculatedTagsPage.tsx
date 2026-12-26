import { useCallback, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Calculator, Code2, GitBranch, Pencil, Plus, Trash2, Wand2 } from '@/components/icons';

import { calcApi, CalculatedTag, CalcRequest, CalcTrigger, formatMs, parseDuration } from '@/api/calc';
import { areasApi } from '@/api/areas';
import { sitesApi } from '@/api/sites';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { ExpressionEditor } from '@/components/calc/ExpressionEditor';
import i18n from '@/i18n';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { RowActions } from '@/components/table/RowActions';
import { CalcBuilder } from '@/components/calc/ExpressionBuilder';

const formatTime = (iso: string | null) =>
    iso ? new Date(iso).toLocaleString(i18n.language, { hour: '2-digit', minute: '2-digit', second: '2-digit', day: '2-digit', month: '2-digit' }) : '—';

function formatCalcValue(c: CalculatedTag): string {
    const v = c.status.last_value;
    if (v === null || v === undefined) return '—';
    return `${v.toFixed(Math.max(0, Math.min(10, c.decimals)))}${c.unit ? ' ' + c.unit : ''}`;
}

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

const CalculatedTagsPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const { data: list = [], isLoading, error: listError, refetch } = useQuery({
        queryKey: ['calculated-tags'],
        queryFn: calcApi.list,
        refetchInterval: 5000,
    });
    const { data: areas = [] } = useQuery({ queryKey: ['areas'], queryFn: () => areasApi.getAll() });
    const { data: sites = [] } = useQuery({ queryKey: ['sites'], queryFn: () => sitesApi.getAll() });
    const siteName = useMemo(() => new Map(sites.map((s) => [s.id, s.name])), [sites]);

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
    const valid = draft.alias.trim() !== '' && draft.area_id !== null && draft.expression.trim() !== '' && exprOk
        && periodValid && Number.isInteger(decimals) && decimals >= 0 && decimals <= 10;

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

    const { data: deps } = useQuery({
        queryKey: ['calc-deps', depsFor?.tag_id],
        queryFn: () => calcApi.dependencies(depsFor?.tag_id),
        enabled: depsFor !== null,
    });

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('calcPage.title')}
                icon={Calculator}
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
                    <EmptyState icon={Calculator} title={t('coreTables.calc.empty_title')} description={t('coreTables.calc.empty_desc')}
                        action={isAdmin && areas.length > 0 ? (
                            <Button onClick={openCreate}><Wand2 size={16} aria-hidden /> {t('coreTables.calc.empty_cta')}</Button>
                        ) : undefined} />
                </div>
            ) : (

            <div className="rounded-md border bg-card overflow-x-auto">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('calcPage.alias')}</TableHead>
                            <TableHead>{t('calcPage.area')}</TableHead>
                            <TableHead>{t('calcPage.expression')}</TableHead>
                            <TableHead>{t('calcPage.trigger')}</TableHead>
                            <TableHead>{t('calcPage.last_value')}</TableHead>
                            <TableHead>{t('calcPage.last_eval')}</TableHead>
                            <TableHead className="text-right">{t('common.actions')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {list.map((c) => (
                            <TableRow key={c.tag_id}>
                                <TableCell className="font-semibold">
                                    {c.alias}
                                    <div className="text-xs font-mono font-normal text-muted-foreground">t{c.tag_id}</div>
                                </TableCell>
                                <TableCell className="text-sm">{c.site_name} / {c.area_name}</TableCell>
                                <TableCell className="max-w-[320px]">
                                    <code className="text-xs break-all">{c.expression}</code>
                                    {c.status.last_error && (
                                        <div className="text-xs text-status-critical mt-1">{c.status.last_error}</div>
                                    )}
                                </TableCell>
                                <TableCell className="text-sm">
                                    {c.trigger === 'periodic' ? t('calcPage.every', { period: formatMs(c.period_ms) }) : t('calcPage.on_change')}
                                    {!c.enabled && <StatusBadge tone="neutral" className="ml-2">{t('calcPage.disabled')}</StatusBadge>}
                                </TableCell>
                                <TableCell className="font-mono text-sm">
                                    {formatCalcValue(c)}
                                    {c.status.last_quality !== null && c.status.last_quality !== 0 && (
                                        <StatusBadge tone="warning" className="ml-2">{t('calcPage.quality_bad')}</StatusBadge>
                                    )}
                                </TableCell>
                                <TableCell className="text-xs font-mono">{formatTime(c.status.last_eval_at)}</TableCell>
                                <TableCell className="text-right">
                                    <RowActions label={c.alias} actions={[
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
                                    ]} />
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
            )}

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-w-2xl max-h-[90vh] overflow-y-auto">
                    <DialogHeader>
                        <DialogTitle>{editing ? t('calcPage.edit_title') : t('calcPage.new_title')}</DialogTitle>
                        <DialogDescription>{t('calcPage.dialog_desc')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-4 py-2">
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                            <div className="grid gap-1">
                                <Label htmlFor="calc-alias">{t('calcPage.alias')}</Label>
                                <Input id="calc-alias" value={draft.alias} onChange={(e) => set('alias', e.target.value)}
                                    placeholder="energia_linea_1" />
                                <p className="text-xs text-muted-foreground">{t('coreTables.calc.alias_hint')}</p>
                            </div>
                            <div className="grid content-start gap-1">
                                <Label>{t('calcPage.area')}</Label>
                                <Select value={draft.area_id ? String(draft.area_id) : ''} disabled={editing !== null}
                                    onValueChange={(v) => set('area_id', Number(v))}>
                                    <SelectTrigger><SelectValue placeholder={t('calcPage.choose_area')} /></SelectTrigger>
                                    <SelectContent>
                                        {areas.map((a) => (
                                            <SelectItem key={a.id} value={String(a.id)}>
                                                {siteName.get(a.site_id) ? `${siteName.get(a.site_id)} / ` : ''}{a.name}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </div>
                        </div>
                        <Tabs value={exprTab} onValueChange={(v) => setExprTab(v as 'builder' | 'expression')}>
                            <TabsList>
                                <TabsTrigger value="builder" className="gap-1.5" data-testid="builder-tab"><Wand2 size={16} aria-hidden /> {t('exprBuilder.tab_builder')}</TabsTrigger>
                                <TabsTrigger value="expression" className="gap-1.5"><Code2 size={16} aria-hidden /> {t('exprBuilder.tab_expression')}</TabsTrigger>
                            </TabsList>
                            <TabsContent value="builder" className="pt-2">
                                <CalcBuilder test={test} excludeTagId={editing?.tag_id} onApply={(r) => {
                                    setDraft((d) => ({
                                        ...d, expression: r.expression, trigger: r.trigger, period: r.period ?? d.period,
                                        unit: d.unit || r.unit || '',
                                    }));
                                    setExprTab('expression');
                                }} />
                            </TabsContent>
                            <TabsContent value="expression" className="pt-2">
                            <div className="grid gap-1">
                                <Label htmlFor="calc-expr">{t('calcPage.expression')}</Label>
                                <ExpressionEditor id="calc-expr" value={draft.expression} onChange={(v) => set('expression', v)}
                                    test={test} excludeTagId={editing?.tag_id} onResult={setExprOk} scope={`calc-${editing?.tag_id ?? 0}`}
                                    placeholder='integral(potenza, "15m")' />
                                <p className="text-xs text-muted-foreground">{t('calcPage.expression_help')}</p>
                            </div>
                            </TabsContent>
                        </Tabs>
                        <div className="grid grid-cols-2 sm:grid-cols-4 gap-3">
                            <div className="grid gap-1">
                                <Label htmlFor="calc-unit">{t('calcPage.unit')}</Label>
                                <Input id="calc-unit" value={draft.unit} onChange={(e) => set('unit', e.target.value)} placeholder="kWh" />
                            </div>
                            <div className="grid gap-1">
                                <Label htmlFor="calc-dec">{t('calcPage.decimals')}</Label>
                                <Input id="calc-dec" type="number" min={0} max={10} value={draft.decimals}
                                    onChange={(e) => set('decimals', e.target.value)} />
                            </div>
                            <div className={draft.trigger === 'periodic' ? 'grid gap-1' : 'col-span-2 grid gap-1'}>
                                <Label title={t('coreTables.calc.trigger_hint')}>{t('calcPage.trigger')}</Label>
                                <Select value={draft.trigger} onValueChange={(v) => set('trigger', v as CalcTrigger)}>
                                    <SelectTrigger><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="on_change">{t('calcPage.on_change')}</SelectItem>
                                        <SelectItem value="periodic">{t('calcPage.periodic')}</SelectItem>
                                    </SelectContent>
                                </Select>
                            </div>
                            {draft.trigger === 'periodic' && (
                                <div className="grid gap-1">
                                    <Label htmlFor="calc-period">{t('calcPage.period')}</Label>
                                    <Input id="calc-period" value={draft.period} onChange={(e) => set('period', e.target.value)}
                                        placeholder="15m" className={periodValid ? '' : 'border-destructive'} aria-invalid={!periodValid} />
                                </div>
                            )}
                        </div>
                        <div className="grid gap-1">
                            <Label htmlFor="calc-desc">{t('calcPage.description')}</Label>
                            <Input id="calc-desc" value={draft.description} onChange={(e) => set('description', e.target.value)} />
                        </div>
                        <div className="flex flex-wrap gap-6">
                            <label className="flex items-center gap-2 text-sm">
                                <Switch checked={draft.enabled} onCheckedChange={(v) => set('enabled', v)} /> {t('calcPage.enabled')}
                            </label>
                            <label className="flex items-center gap-2 text-sm">
                                <Switch checked={draft.historize} onCheckedChange={(v) => set('historize', v)} /> {t('calcPage.historize')}
                            </label>
                        </div>
                    </div>
                    <DialogFooter>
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
                    {deps && depsFor && (() => {
                        const me = `t${depsFor.tag_id}`;
                        const name = (id: string) => {
                            const n = deps.nodes.find((x) => x.id === id);
                            return n ? `${n.name || id} (${n.kind === 'rule' ? t('calcPage.kind_rule') : n.kind === 'calculated' ? t('calcPage.kind_calc') : t('calcPage.kind_tag')})` : id;
                        };
                        const reads = deps.edges.filter((e) => e.to === me).map((e) => name(e.from));
                        const readBy = deps.edges.filter((e) => e.from === me).map((e) => name(e.to));
                        return (
                            <div className="grid gap-3 text-sm">
                                <div>
                                    <p className="font-semibold">{t('calcPage.reads')}</p>
                                    <ul className="list-disc list-inside text-muted-foreground">{reads.map((r) => <li key={r}>{r}</li>)}</ul>
                                </div>
                                <div>
                                    <p className="font-semibold">{t('calcPage.read_by')}</p>
                                    {readBy.length === 0
                                        ? <p className="text-muted-foreground">{t('calcPage.read_by_none')}</p>
                                        : <ul className="list-disc list-inside text-muted-foreground">{readBy.map((r) => <li key={r}>{r}</li>)}</ul>}
                                </div>
                            </div>
                        );
                    })()}
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default CalculatedTagsPage;
