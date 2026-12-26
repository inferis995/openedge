// Production scheduling (docs/modules/SCHEDULING.md): the plans, the Gantt, the
// orders' terms, the machines' calendars, the setup matrix and the blocks.
// Everybody reads; administrators and the organization's planners plan.
import { useCallback, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router-dom';
import { AlertTriangle, CalendarRange, Plus, RefreshCw, Trash2 } from '@/components/icons';
import { isAxiosError } from 'axios';
import { toast } from 'sonner';

import { schedulingApi, type Conflict, type Direction, type PlanView, type Rule, type SchedOp } from '@/api/scheduling';
import { useCustomFields } from '@/hooks/useCustomFields';
import { PageHeader } from '@/components/ui/page-header';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { SearchInput, Segmented, Toolbar } from '@/components/ui/filters';
import { MoreActions } from '@/components/ui/more-actions';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { InfoTip } from '@/components/verticals/kit';
import { fmtWhen } from '@/lib/mesFormat';
import { NEUTRAL, orderColors, STATUS_COLOR } from '@/components/scheduling/colors';
import { Gantt, GanttLegend, type GanttMode } from '@/components/scheduling/Gantt';
import { OpDetails } from '@/components/scheduling/OpDetails';
import { BlocksTab, MatrixTab, ResourcesTab } from '@/components/scheduling/PlanningData';
import { CompareTab, OrdersTab, PlanKpis } from '@/components/scheduling/OrdersAndCompare';
import { fmtDuration, indexPlan, type Zoom } from '@/lib/scheduling/gantt';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';

/** Words of different length: each choice as wide as its own. */
const SEG = '[&>button]:shrink-0 [&>button]:basis-auto';

type ColorBy = 'order' | 'status' | `cf:${string}`;

function conflictsOf(e: unknown): Conflict[] | null {
    if (isAxiosError(e) && e.response?.status === 409) {
        const d = e.response.data as { conflicts?: Conflict[] };
        return d.conflicts ?? [];
    }
    return null;
}

const SchedulingPage = () => {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [params, setParams] = useSearchParams();
    const [tab, setTab] = useState(params.get('tab') ?? 'gantt');
    const [mode, setMode] = useState<GanttMode>('resource');
    const [zoom, setZoom] = useState<Zoom>('day');
    const [colorBy, setColorBy] = useState<ColorBy>('order');
    const [selected, setSelected] = useState<string | null>(null);
    const [nowSignal, setNowSignal] = useState(0);
    const [creating, setCreating] = useState(false);
    const [find, setFind] = useState('');

    const me = useQuery({ queryKey: ['sched-me'], queryFn: schedulingApi.me, staleTime: 60_000 });
    const plans = useQuery({ queryKey: ['sched-plans'], queryFn: schedulingApi.plans, refetchInterval: 60_000 });
    const health = useQuery({ queryKey: ['sched-status'], queryFn: schedulingApi.status, refetchInterval: 30_000 });
    const planList = useMemo(() => plans.data ?? [], [plans.data]);
    const chosen = Number(params.get('plan')) || undefined;
    const planId = chosen ?? planList.find((p) => p.status === 'published')?.id ?? planList.find((p) => p.status === 'draft')?.id;
    const plan = useQuery({ queryKey: ['sched-plan', planId], queryFn: () => schedulingApi.plan(planId ?? 0), enabled: !!planId, refetchInterval: 60_000 });
    const view = plan.data;
    const idx = useMemo(() => (view ? indexPlan(view) : null), [view]);
    const canPlan = !!me.data?.can_plan;
    const isDraft = view?.plan.status === 'draft';
    const canEdit = canPlan && isDraft;
    const orderFields = useCustomFields('production_order');
    const choiceFields = orderFields.defs.filter((d) => d.type === 'choice');

    const selectPlan = (id: number) => {
        const p = new URLSearchParams(params);
        p.set('plan', String(id));
        setParams(p, { replace: true });
        setSelected(null);
    };
    const refresh = useCallback(() => {
        void qc.invalidateQueries({ queryKey: ['sched-plan'] });
        void qc.invalidateQueries({ queryKey: ['sched-plans'] });
        void qc.invalidateQueries({ queryKey: ['sched-status'] });
    }, [qc]);

    const describe = useCallback((c: Conflict) => {
        const names = (c.keys ?? []).slice(1).map((k) => {
            const op = idx?.ops.get(k);
            const code = op ? idx?.orders.get(op.order_id)?.code : undefined;
            return op ? `${code ?? ''} ${op.name}`.trim() : k;
        });
        const subject = (() => {
            const op = c.keys?.[0] ? idx?.ops.get(c.keys[0]) : undefined;
            if (op) return `${idx?.orders.get(op.order_id)?.code ?? ''} ${op.name}`.trim();
            if (c.order_id) return idx?.orders.get(c.order_id)?.code ?? '';
            if (c.resource) return view?.resources.find((r) => r.id === c.resource)?.name ?? '';
            return '';
        })();
        const key = c.message === 'precedence_next' ? 'precedence_next' : c.kind;
        return t(`sched.conflict.${key}`, { defaultValue: c.message, subject, other: names.join(', '), time: fmtDuration((c.minutes ?? 0) * 60), count: Math.round(c.minutes ?? 0) });
    }, [t, idx, view]);

    const showConflicts = useCallback((title: string, list: Conflict[]) => {
        toast.error(title, { description: list.slice(0, 4).map(describe).join('. ') || undefined, duration: 8000 });
    }, [describe]);

    const create = useMutation({
        mutationFn: schedulingApi.create,
        onSuccess: (v) => {
            showApiSuccess(t('sched.created', { n: v.kpi.scheduled }));
            qc.setQueryData(['sched-plan', v.plan.id], v);
            void qc.invalidateQueries({ queryKey: ['sched-plans'] });
            selectPlan(v.plan.id);
            setCreating(false);
        },
        onError: (e) => showApiError(e),
    });
    const rerun = useMutation({
        mutationFn: (x: { rule?: Rule; direction?: Direction }) => schedulingApi.rerun(planId ?? 0, x.rule, x.direction),
        onSuccess: (v) => { qc.setQueryData(['sched-plan', v.plan.id], v); void qc.invalidateQueries({ queryKey: ['sched-plans'] }); showApiSuccess(t('sched.rerun_done')); },
        onError: (e) => showApiError(e),
    });
    const publish = useMutation({
        mutationFn: () => schedulingApi.publish(planId ?? 0),
        onSuccess: () => { showApiSuccess(t('sched.published')); refresh(); },
        onError: (e) => {
            const list = conflictsOf(e);
            if (list) showConflicts(t('sched.publish_refused'), list);
            else showApiError(e);
        },
    });
    const remove = useMutation({
        mutationFn: () => schedulingApi.remove(planId ?? 0),
        onSuccess: () => {
            const p = new URLSearchParams(params);
            p.delete('plan');
            // Out of the list at once: the page would read the deleted plan again.
            qc.setQueryData<typeof planList>(['sched-plans'], (l) => l?.filter((x) => x.id !== planId));
            setParams(p, { replace: true });
            void qc.invalidateQueries({ queryKey: ['sched-plans'] });
            void qc.invalidateQueries({ queryKey: ['sched-status'] });
        },
        onError: (e) => showApiError(e),
    });

    const onMove = useCallback(async (key: string, resource: number, start: string) => {
        if (!planId) return false;
        try {
            await schedulingApi.move(planId, key, resource, start);
            await qc.invalidateQueries({ queryKey: ['sched-plan', planId] });
            void qc.invalidateQueries({ queryKey: ['sched-plans'] });
            return true;
        } catch (e) {
            const list = conflictsOf(e);
            if (list) showConflicts(t('sched.move_refused'), list);
            else showApiError(e);
            return false;
        }
    }, [planId, qc, showConflicts, t]);
    const onPin = useCallback(async (key: string, pinned: boolean) => {
        if (!planId) return;
        try {
            await schedulingApi.pin(planId, key, pinned);
            await qc.invalidateQueries({ queryKey: ['sched-plan', planId] });
        } catch (e) {
            showApiError(e);
        }
    }, [planId, qc]);

    // By the order's place in time, so that bars next to each other differ.
    const byOrder = useMemo(() => {
        const start = new Map<number, string>();
        for (const o of view?.ops ?? []) if (o.start && (start.get(o.order_id) ?? '9') > o.start) start.set(o.order_id, o.start);
        return orderColors([...(view?.orders ?? [])].sort((a, b) => (start.get(a.id) ?? '9').localeCompare(start.get(b.id) ?? '9') || a.id - b.id));
    }, [view]);
    const colorOf = useCallback((op: SchedOp) => {
        if (colorBy === 'status') return STATUS_COLOR[op.status] ?? NEUTRAL;
        if (colorBy.startsWith('cf:')) {
            const def = choiceFields.find((d) => d.key === colorBy.slice(3));
            const v = idx?.orders.get(op.order_id)?.custom?.[colorBy.slice(3)];
            return def?.options?.find((o) => o.value === v)?.color || NEUTRAL;
        }
        return byOrder.get(op.order_id) ?? NEUTRAL;
    }, [colorBy, choiceFields, idx, byOrder]);

    const selectedOp = selected ? idx?.ops.get(selected) : undefined;
    const errors = view?.conflicts.filter((c) => c.severity === 'error') ?? [];
    const warnings = view?.conflicts.filter((c) => c.severity === 'warning') ?? [];
    const placedOrders = new Set(view?.ops.filter((o) => o.placed).map((o) => o.order_id)).size;
    const published = planList.find((p) => p.status === 'published');
    const h = health.data;

    const findOrder = () => {
        const q = find.trim().toLowerCase();
        if (!q || !view) return;
        const order = view.orders.find((o) => o.code.toLowerCase().includes(q));
        const op = order ? view.ops.filter((o) => o.order_id === order.id && o.placed).sort((a, b) => (a.start ?? '').localeCompare(b.start ?? ''))[0] : undefined;
        if (op) setSelected(op.key);
        else toast.info(t('sched.find_none'));
    };

    const infeasible = !!h && h.plan_id > 0 && !h.feasible;
    const replan = (
        <Button variant="outline" disabled={create.isPending} onClick={() => create.mutate({ replan: true })}>
            <RefreshCw className="size-4" />{t('sched.replan')}
        </Button>
    );
    const newPlan = <Button variant={canEdit ? 'outline' : 'default'} onClick={() => setCreating(true)}><Plus className="size-4" />{t('sched.new_plan')}</Button>;
    const askPublish = async () => {
        if (await confirmAction({ title: t('sched.publish_q'), description: t('sched.publish_desc') })) publish.mutate();
    };
    const askRemove = async () => {
        if (await confirmAction({ title: t('sched.delete_q', { name: view?.plan.name }), destructive: true })) remove.mutate();
    };
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('sched.title')}
                description={t('sched.description')}
                secondaryActions={canPlan && published && !infeasible ? replan : undefined}
                actions={canPlan && planList.length > 0 ? newPlan : undefined}
            />

            {h && infeasible && (
                <Alert variant="destructive">
                    <AlertTriangle aria-hidden />
                    <AlertTitle>{t('sched.health.infeasible', { name: h.name })}</AlertTitle>
                    <AlertDescription className="space-y-3">
                        <ul>
                            {h.issues.filter((i) => i.severity === 'error').slice(0, 5).map((i, k) => <li key={k}>{describe(i)}</li>)}
                        </ul>
                        {canPlan && replan}
                    </AlertDescription>
                </Alert>
            )}
            {h && h.plan_id > 0 && h.feasible && h.issues.length > 0 && (
                <Alert variant="warning" role="status">
                    <AlertTriangle aria-hidden />
                    <AlertTitle>{t('sched.health.warnings', { n: h.issues.length })}</AlertTitle>
                    <AlertDescription><ul>{h.issues.slice(0, 3).map((i, k) => <li key={k}>{describe(i)}</li>)}</ul></AlertDescription>
                </Alert>
            )}

            <QueryState isLoading={plans.isLoading} error={plans.error} onRetry={() => void plans.refetch()} skeleton="cards">
                {planList.length === 0 ? (
                    <EmptyState className="rounded-lg border bg-card" icon={CalendarRange} title={t('sched.empty.title')} description={t('sched.empty.description')}
                        action={canPlan ? <Button onClick={() => setCreating(true)}>{t('sched.empty.action')}</Button> : undefined} />
                ) : (
                    <div className="space-y-6">
                        <div className="space-y-4">
                            <Toolbar className="gap-x-3">
                                <NativeSelect className="w-full font-medium sm:w-72" aria-label={t('sched.plan')} value={planId ?? ''} onChange={(e) => selectPlan(Number(e.target.value))}>
                                    {planList.map((p) => <option key={p.id} value={p.id}>{p.name} ({t(`sched.status.${p.status}`).toLowerCase()})</option>)}
                                </NativeSelect>
                                {view && (
                                    <span className="flex flex-wrap items-center gap-x-2 text-sm">
                                        <StatusBadge tone={view.plan.status === 'published' ? 'good' : view.plan.status === 'draft' ? 'info' : 'neutral'}>{t(`sched.status.${view.plan.status}`)}</StatusBadge>
                                        {view.plan.published_at && <span className="text-muted-foreground">{t('sched.published_at', { at: fmtWhen(view.plan.published_at), by: view.plan.published_by })}</span>}
                                        {canPlan && view.plan.status === 'published' && <InfoTip className="-ml-1.5">{t('sched.published_readonly')}</InfoTip>}
                                        {!canEdit && <span className="text-muted-foreground">{t(`sched.rule.${view.plan.rule}`)}, {t(`sched.direction.${view.plan.direction}`).toLowerCase()}</span>}
                                        {errors.length === 0 && isDraft && <span className="text-muted-foreground">{t('sched.ready_to_publish')}</span>}
                                    </span>
                                )}
                                {view && canEdit && (
                                    <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
                                        <NativeSelect className="w-full sm:w-52" aria-label={t('sched.rule_label')} value={view.plan.rule}
                                            onChange={(e) => rerun.mutate({ rule: e.target.value as Rule })}>
                                            {(['edd', 'priority', 'setup'] as Rule[]).map((r) => <option key={r} value={r}>{t(`sched.rule.${r}`)}</option>)}
                                        </NativeSelect>
                                        <NativeSelect className="w-full sm:w-52" aria-label={t('sched.direction_label')} value={view.plan.direction}
                                            onChange={(e) => rerun.mutate({ direction: e.target.value as Direction })}>
                                            {(['forward', 'backward'] as Direction[]).map((d) => <option key={d} value={d}>{t(`sched.direction.${d}`)}</option>)}
                                        </NativeSelect>
                                        <Button variant="outline" disabled={rerun.isPending} onClick={() => rerun.mutate({})}><RefreshCw className={cn('size-4', rerun.isPending && 'animate-spin')} />{t('sched.rerun')}</Button>
                                        <Button disabled={publish.isPending || errors.length > 0} title={errors.length ? t('sched.publish_blocked') : undefined} onClick={() => void askPublish()}>{t('sched.publish')}</Button>
                                        <MoreActions actions={[{ id: 'delete', label: t('sched.delete_plan'), icon: Trash2, destructive: true, onSelect: () => void askRemove() }]} />
                                    </div>
                                )}
                            </Toolbar>
                            {view && <PlanKpis view={view} />}
                        </div>

                        <QueryState isLoading={plan.isLoading} error={plan.error} onRetry={() => void plan.refetch()} skeleton="cards">
                            {view && idx && (
                                <Tabs value={tab} onValueChange={setTab}>
                                    <TabsList>
                                        <TabsTrigger value="gantt">{t('sched.tab.gantt')}</TabsTrigger>
                                        <TabsTrigger value="orders">{t('sched.tab.orders')}</TabsTrigger>
                                        <TabsTrigger value="compare">{t('sched.tab.compare')}</TabsTrigger>
                                        <TabsTrigger value="resources">{t('sched.tab.resources')}</TabsTrigger>
                                        <TabsTrigger value="matrix">{t('sched.tab.matrix')}</TabsTrigger>
                                        <TabsTrigger value="blocks">{t('sched.tab.blocks')}</TabsTrigger>
                                    </TabsList>
                                    <TabsContent value="gantt" className="space-y-3 pt-3">
                                        <Toolbar>
                                            <Segmented className={SEG} label={t('sched.view_label')} value={mode} onValueChange={setMode}
                                                options={(['resource', 'order'] as GanttMode[]).map((m) => ({ value: m, label: t(`sched.view.${m}`) }))} />
                                            <Segmented className={SEG} label={t('sched.zoom_label')} value={zoom} onValueChange={setZoom}
                                                options={(['hour', 'day', 'week'] as Zoom[]).map((z) => ({ value: z, label: t(`sched.zoom.${z}`) }))} />
                                            <Button variant="outline" onClick={() => setNowSignal((n) => n + 1)}>{t('sched.today')}</Button>
                                            <NativeSelect className="w-full sm:w-48" aria-label={t('sched.color_label')} value={colorBy} onChange={(e) => setColorBy(e.target.value as ColorBy)}>
                                                <option value="order">{t('sched.color.order')}</option>
                                                <option value="status">{t('sched.color.status')}</option>
                                                {choiceFields.map((d) => <option key={d.key} value={`cf:${d.key}`}>{t('sched.color.field', { field: i18n.language.startsWith('en') && d.label_en ? d.label_en : d.label })}</option>)}
                                            </NativeSelect>
                                            <form className="w-full sm:w-44" onSubmit={(e) => { e.preventDefault(); findOrder(); }}>
                                                <SearchInput className="sm:w-full" value={find} onValueChange={setFind} placeholder={t('sched.find')} aria-label={t('sched.find')} enterKeyHint="search" />
                                            </form>
                                            {canEdit && <InfoTip>{t('sched.drag_hint')}</InfoTip>}
                                        </Toolbar>
                                        <div className={cn('grid grid-cols-[minmax(0,1fr)] items-start gap-4', selectedOp && 'xl:grid-cols-[minmax(0,1fr)_20rem]')}>
                                            <div className="overflow-hidden rounded-lg border bg-card">
                                                <Gantt view={view} idx={idx} mode={mode} zoom={zoom} colorOf={colorOf} canEdit={canEdit} selected={selected}
                                                    onSelect={setSelected} onMove={onMove} onTogglePin={(k) => void onPin(k, !idx.ops.get(k)?.pinned)} describe={describe}
                                                    nowSignal={nowSignal} height={Math.min(640, 44 + Math.max(2, mode === 'resource' ? view.resources.length : placedOrders) * 40 + 18)} />
                                                <GanttLegend />
                                            </div>
                                            {selectedOp && (
                                                <OpDetails view={view} op={selectedOp} canEdit={canPlan} onClose={() => setSelected(null)} onPin={(k, p) => void onPin(k, p)}
                                                    onReassign={(k, r) => { const op = idx.ops.get(k); if (op?.start) void onMove(k, r, op.start); }} />
                                            )}
                                        </div>
                                        {(errors.length > 0 || warnings.length > 0) && (
                                            <details className="rounded-lg border bg-card" open={errors.length > 0}>
                                                <summary className="cursor-pointer px-4 py-3 text-sm font-semibold">{[errors.length && t('sched.count_errors', { count: errors.length }), warnings.length && t('sched.count_warnings', { count: warnings.length })].filter(Boolean).join(', ')}</summary>
                                                <ul className="max-h-72 divide-y overflow-auto border-t text-sm">
                                                    {[...errors, ...warnings].slice(0, 200).map((c, i) => (
                                                        <li key={i}>
                                                            <button type="button" className="flex min-h-10 w-full items-center gap-3 px-4 py-2 text-left hover:bg-accent focus-visible:-outline-offset-2" onClick={() => c.keys?.[0] && setSelected(c.keys[0])}>
                                                                <AlertTriangle className={cn('size-4 shrink-0', c.severity === 'error' ? 'text-status-critical' : 'text-status-warning')} aria-label={t(`sched.severity.${c.severity === 'error' ? 'error' : 'warning'}`)} />
                                                                {describe(c)}
                                                            </button>
                                                        </li>
                                                    ))}
                                                </ul>
                                            </details>
                                        )}
                                    </TabsContent>
                                    <TabsContent value="orders">
                                        <OrdersTab view={view} canEdit={canPlan} onChanged={refresh} onShow={(id) => {
                                            const op = view.ops.find((o) => o.order_id === id && o.placed);
                                            if (op) { setSelected(op.key); setTab('gantt'); }
                                        }} />
                                    </TabsContent>
                                    <TabsContent value="compare"><CompareTab plans={planList} current={planId} /></TabsContent>
                                    <TabsContent value="resources"><ResourcesTab canEdit={canPlan} /></TabsContent>
                                    <TabsContent value="matrix"><MatrixTab canEdit={canPlan} /></TabsContent>
                                    <TabsContent value="blocks"><BlocksTab canEdit={canPlan} /></TabsContent>
                                </Tabs>
                            )}
                        </QueryState>
                    </div>
                )}
            </QueryState>

            <NewPlanDialog open={creating} onClose={() => setCreating(false)} pending={create.isPending} defaults={view?.settings}
                onCreate={(x) => create.mutate(x)} basedOn={isDraft ? view?.plan : undefined} />
        </div>
    );
};

function NewPlanDialog({ open, onClose, onCreate, pending, defaults, basedOn }: {
    open: boolean;
    onClose: () => void;
    onCreate: (x: { name?: string; rule?: Rule; direction?: Direction; based_on?: number }) => void;
    pending: boolean;
    defaults?: PlanView['settings'];
    basedOn?: PlanView['plan'];
}) {
    const { t } = useTranslation();
    const [name, setName] = useState('');
    const [rule, setRule] = useState<Rule | ''>('');
    const [direction, setDirection] = useState<Direction | ''>('');
    const [keep, setKeep] = useState(false);
    return (
        <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader><DialogTitle>{t('sched.new_plan')}</DialogTitle></DialogHeader>
                <form className="space-y-4" onSubmit={(e) => {
                    e.preventDefault();
                    onCreate({ name: name || undefined, rule: rule || undefined, direction: direction || undefined, based_on: keep && basedOn ? basedOn.id : undefined });
                }}>
                    <Field label={t('sched.name')}><Input value={name} maxLength={120} onChange={(e) => setName(e.target.value)} placeholder={t('sched.name_ph')} /></Field>
                    <Field label={t('sched.rule_label')} hint={t(`sched.rule_help.${rule || defaults?.default_rule || 'edd'}`)}>
                        <NativeSelect value={rule} onChange={(e) => setRule(e.target.value as Rule | '')}>
                            <option value="">{t('sched.default_of', { v: t(`sched.rule.${defaults?.default_rule ?? 'edd'}`) })}</option>
                            {(['edd', 'priority', 'setup'] as Rule[]).map((r) => <option key={r} value={r}>{t(`sched.rule.${r}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('sched.direction_label')} hint={t(`sched.direction_help.${direction || defaults?.default_direction || 'forward'}`)}>
                        <NativeSelect value={direction} onChange={(e) => setDirection(e.target.value as Direction | '')}>
                            <option value="">{t('sched.default_of', { v: t(`sched.direction.${defaults?.default_direction ?? 'forward'}`) })}</option>
                            {(['forward', 'backward'] as Direction[]).map((d) => <option key={d} value={d}>{t(`sched.direction.${d}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    {basedOn && (
                        <div className="flex items-center gap-2">
                            <Checkbox id="keep-pins" checked={keep} onCheckedChange={(v) => setKeep(v === true)} />
                            <Label htmlFor="keep-pins" className="font-normal">{t('sched.keep_pins', { name: basedOn.name })}</Label>
                        </div>
                    )}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={pending}>{pending ? t('sched.running') : t('sched.calculate')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

export default SchedulingPage;
