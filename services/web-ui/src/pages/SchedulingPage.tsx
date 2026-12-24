// Production scheduling (docs/modules/SCHEDULING.md): the plans, the Gantt, the
// orders' terms, the machines' calendars, the setup matrix and the blocks.
// Everybody reads; administrators and the organization's planners plan.
import { useCallback, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router-dom';
import { AlertTriangle, CalendarClock, CalendarRange, CheckCircle2, Crosshair, GanttChart, Play, Plus, RefreshCw, Send, Trash2 } from '@/components/icons';
import { isAxiosError } from 'axios';
import { toast } from 'sonner';

import { schedulingApi, type Conflict, type Direction, type PlanView, type Rule, type SchedOp } from '@/api/scheduling';
import { useCustomFields } from '@/hooks/useCustomFields';
import { PageHeader } from '@/components/ui/page-header';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { Gantt, GanttLegend, type GanttMode } from '@/components/scheduling/Gantt';
import { OpDetails } from '@/components/scheduling/OpDetails';
import { BlocksTab, MatrixTab, ResourcesTab } from '@/components/scheduling/PlanningData';
import { CompareTab, OrdersTab, PlanKpis } from '@/components/scheduling/OrdersAndCompare';
import { indexPlan, orderColor, STATUS_COLORS, type Zoom } from '@/lib/scheduling/gantt';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';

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
        return t(`sched.conflict.${key}`, { defaultValue: c.message, subject, other: names.join(', '), minutes: Math.round(c.minutes ?? 0) });
    }, [t, idx, view]);

    const showConflicts = useCallback((title: string, list: Conflict[]) => {
        toast.error(title, { description: list.slice(0, 4).map(describe).join(' · ') || undefined, duration: 8000 });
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
            setParams(p, { replace: true });
            refresh();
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

    const colorOf = useCallback((op: SchedOp) => {
        if (colorBy === 'status') return STATUS_COLORS[op.status] ?? STATUS_COLORS.pending;
        if (colorBy.startsWith('cf:')) {
            const def = choiceFields.find((d) => d.key === colorBy.slice(3));
            const v = idx?.orders.get(op.order_id)?.custom?.[colorBy.slice(3)];
            return def?.options?.find((o) => o.value === v)?.color || 'hsl(215 16% 52%)';
        }
        return orderColor(op.order_id);
    }, [colorBy, choiceFields, idx]);

    const selectedOp = selected ? idx?.ops.get(selected) : undefined;
    const errors = view?.conflicts.filter((c) => c.severity === 'error') ?? [];
    const warnings = view?.conflicts.filter((c) => c.severity === 'warning') ?? [];
    const unplaced = view?.ops.filter((o) => !o.placed && o.status !== 'completed') ?? [];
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

    return (
        <div className="space-y-5">
            <PageHeader
                title={t('sched.title')}
                icon={GanttChart}
                description={t('sched.description')}
                secondaryActions={canPlan && published ? (
                    <Button variant="outline" className="gap-2" disabled={create.isPending} onClick={() => create.mutate({ replan: true })}>
                        <RefreshCw className="size-4" />{t('sched.replan')}
                    </Button>
                ) : undefined}
                actions={canPlan ? <Button className="gap-2" onClick={() => setCreating(true)}><Plus className="size-4" />{t('sched.new_plan')}</Button> : undefined}
            />

            {h && h.plan_id > 0 && !h.feasible && (
                <Alert variant="destructive" role="alert">
                    <AlertTriangle className="size-4" />
                    <AlertTitle>{t('sched.health.infeasible', { name: h.name })}</AlertTitle>
                    <AlertDescription className="space-y-2">
                        <ul className="list-disc pl-4 text-sm">
                            {h.issues.filter((i) => i.severity === 'error').slice(0, 5).map((i, k) => <li key={k}>{describe(i)}</li>)}
                        </ul>
                        {canPlan && <Button size="sm" variant="outline" className="gap-2" onClick={() => create.mutate({ replan: true })} disabled={create.isPending}><RefreshCw className="size-4" />{t('sched.replan')}</Button>}
                    </AlertDescription>
                </Alert>
            )}
            {h && h.plan_id > 0 && h.feasible && h.issues.length > 0 && (
                <div className="flex flex-wrap items-center gap-2 rounded-md border border-status-warning/40 bg-status-warning/10 px-3 py-2 text-sm">
                    <AlertTriangle className="size-4 text-status-warning" />
                    <span>{t('sched.health.warnings', { n: h.issues.length })}</span>
                    <span className="text-muted-foreground">{h.issues.slice(0, 3).map(describe).join(' · ')}</span>
                </div>
            )}

            <QueryState isLoading={plans.isLoading} error={plans.error} onRetry={() => void plans.refetch()} skeleton="cards">
                {planList.length === 0 ? (
                    <EmptyState icon={CalendarRange} title={t('sched.empty.title')} description={t('sched.empty.description')}
                        action={canPlan ? <Button className="gap-2" onClick={() => setCreating(true)}><Play className="size-4" />{t('sched.empty.action')}</Button> : undefined} />
                ) : (
                    <>
                        <div className="flex flex-wrap items-end gap-3">
                            <div className="w-72">
                                <Field label={t('sched.plan')}>
                                    <NativeSelect className="w-full" value={planId ?? ''} onChange={(e) => selectPlan(Number(e.target.value))}>
                                        {planList.map((p) => <option key={p.id} value={p.id}>{p.name} · {t(`sched.status.${p.status}`)}</option>)}
                                    </NativeSelect>
                                </Field>
                            </div>
                            {view && (
                                <div className="flex flex-wrap items-center gap-2 pb-1">
                                    <StatusBadge tone={view.plan.status === 'published' ? 'good' : view.plan.status === 'draft' ? 'info' : 'neutral'}>{t(`sched.status.${view.plan.status}`)}</StatusBadge>
                                    <span className="text-xs text-muted-foreground">{t(`sched.rule.${view.plan.rule}`)} · {t(`sched.direction.${view.plan.direction}`)}
                                        {view.plan.published_at && ` · ${t('sched.published_at', { at: new Date(view.plan.published_at).toLocaleString(i18n.language), by: view.plan.published_by })}`}</span>
                                </div>
                            )}
                            {view && canEdit && (
                                <div className="ml-auto flex flex-wrap gap-2">
                                    <NativeSelect className="h-9 w-48" aria-label={t('sched.rule_label')} value={view.plan.rule}
                                        onChange={(e) => rerun.mutate({ rule: e.target.value as Rule })}>
                                        {(['edd', 'priority', 'setup'] as Rule[]).map((r) => <option key={r} value={r}>{t(`sched.rule.${r}`)}</option>)}
                                    </NativeSelect>
                                    <NativeSelect className="h-9 w-40" aria-label={t('sched.direction_label')} value={view.plan.direction}
                                        onChange={(e) => rerun.mutate({ direction: e.target.value as Direction })}>
                                        {(['forward', 'backward'] as Direction[]).map((d) => <option key={d} value={d}>{t(`sched.direction.${d}`)}</option>)}
                                    </NativeSelect>
                                    <Button variant="outline" className="gap-2" disabled={rerun.isPending} onClick={() => rerun.mutate({})}><RefreshCw className={cn('size-4', rerun.isPending && 'animate-spin')} />{t('sched.rerun')}</Button>
                                    <Button variant="ghost" size="icon" aria-label={t('sched.delete_plan')} onClick={async () => {
                                        if (await confirmAction({ title: t('sched.delete_q', { name: view.plan.name }), destructive: true })) remove.mutate();
                                    }}><Trash2 className="size-4" /></Button>
                                    <Button className="gap-2" disabled={publish.isPending || errors.length > 0} title={errors.length ? t('sched.publish_blocked') : undefined}
                                        onClick={async () => {
                                            if (await confirmAction({ title: t('sched.publish_q'), description: t('sched.publish_desc') })) publish.mutate();
                                        }}><Send className="size-4" />{t('sched.publish')}</Button>
                                </div>
                            )}
                        </div>

                        <QueryState isLoading={plan.isLoading} error={plan.error} onRetry={() => void plan.refetch()} skeleton="cards">
                            {view && idx && (
                                <>
                                    <PlanKpis view={view} />
                                    {!isDraft && canPlan && view.plan.status === 'published' && (
                                        <p className="text-sm text-muted-foreground">{t('sched.published_readonly')}</p>
                                    )}
                                    <Tabs value={tab} onValueChange={setTab}>
                                        <TabsList className="flex-wrap">
                                            <TabsTrigger value="gantt">{t('sched.tab.gantt')}</TabsTrigger>
                                            <TabsTrigger value="orders">{t('sched.tab.orders')}</TabsTrigger>
                                            <TabsTrigger value="compare">{t('sched.tab.compare')}</TabsTrigger>
                                            <TabsTrigger value="resources">{t('sched.tab.resources')}</TabsTrigger>
                                            <TabsTrigger value="matrix">{t('sched.tab.matrix')}</TabsTrigger>
                                            <TabsTrigger value="blocks">{t('sched.tab.blocks')}</TabsTrigger>
                                        </TabsList>
                                        <TabsContent value="gantt" className="space-y-3 pt-3">
                                            <div className="flex flex-wrap items-center gap-2">
                                                <div className="inline-flex rounded-md border p-0.5" role="group" aria-label={t('sched.view_label')}>
                                                    {(['resource', 'order'] as GanttMode[]).map((m) => (
                                                        <Button key={m} size="sm" variant={mode === m ? 'secondary' : 'ghost'} aria-pressed={mode === m} onClick={() => setMode(m)}>{t(`sched.view.${m}`)}</Button>
                                                    ))}
                                                </div>
                                                <div className="inline-flex rounded-md border p-0.5" role="group" aria-label={t('sched.zoom_label')}>
                                                    {(['hour', 'day', 'week'] as Zoom[]).map((z) => (
                                                        <Button key={z} size="sm" variant={zoom === z ? 'secondary' : 'ghost'} aria-pressed={zoom === z} onClick={() => setZoom(z)}>{t(`sched.zoom.${z}`)}</Button>
                                                    ))}
                                                </div>
                                                <NativeSelect className="h-9 w-52" aria-label={t('sched.color_label')} value={colorBy} onChange={(e) => setColorBy(e.target.value as ColorBy)}>
                                                    <option value="order">{t('sched.color.order')}</option>
                                                    <option value="status">{t('sched.color.status')}</option>
                                                    {choiceFields.map((d) => <option key={d.key} value={`cf:${d.key}`}>{t('sched.color.field', { field: i18n.language.startsWith('en') && d.label_en ? d.label_en : d.label })}</option>)}
                                                </NativeSelect>
                                                <Button size="sm" variant="outline" className="gap-1.5" onClick={() => setNowSignal((n) => n + 1)}><CalendarClock className="size-4" />{t('sched.today')}</Button>
                                                <form className="flex gap-1.5" onSubmit={(e) => { e.preventDefault(); findOrder(); }}>
                                                    <Input className="h-9 w-40" value={find} onChange={(e) => setFind(e.target.value)} placeholder={t('sched.find')} aria-label={t('sched.find')} />
                                                    <Button size="sm" variant="ghost" type="submit" aria-label={t('sched.find')}><Crosshair className="size-4" /></Button>
                                                </form>
                                                {canEdit && <span className="text-xs text-muted-foreground">{t('sched.drag_hint')}</span>}
                                            </div>
                                            <div className={cn('grid gap-3', selectedOp && 'xl:grid-cols-[minmax(0,1fr)_320px]')}>
                                                <Gantt view={view} idx={idx} mode={mode} zoom={zoom} colorOf={colorOf} canEdit={canEdit} selected={selected}
                                                    onSelect={setSelected} onMove={onMove} onTogglePin={(k) => void onPin(k, !idx.ops.get(k)?.pinned)} describe={describe}
                                                    nowSignal={nowSignal} height={Math.min(640, 44 + Math.max(4, mode === 'resource' ? view.resources.length : view.orders.length) * 40 + 18)} />
                                                {selectedOp && (
                                                    <OpDetails view={view} op={selectedOp} canEdit={canPlan} onClose={() => setSelected(null)} onPin={(k, p) => void onPin(k, p)}
                                                        onReassign={(k, r) => { const op = idx.ops.get(k); if (op?.start) void onMove(k, r, op.start); }} />
                                                )}
                                            </div>
                                            <GanttLegend />
                                            {(errors.length > 0 || warnings.length > 0 || unplaced.length > 0) && (
                                                <details className="rounded-md border p-3" open={errors.length > 0}>
                                                    <summary className="cursor-pointer text-sm font-medium">
                                                        {t('sched.conflicts_summary', { errors: errors.length, warnings: warnings.length })}
                                                    </summary>
                                                    <ul className="mt-2 max-h-64 space-y-1 overflow-auto text-sm">
                                                        {[...errors, ...warnings].slice(0, 200).map((c, i) => (
                                                            <li key={i} className="flex items-start gap-2">
                                                                {c.severity === 'error' ? <AlertTriangle className="mt-0.5 size-4 shrink-0 text-status-critical" /> : <AlertTriangle className="mt-0.5 size-4 shrink-0 text-status-warning" />}
                                                                <button type="button" className="text-left hover:underline" onClick={() => c.keys?.[0] && setSelected(c.keys[0])}>{describe(c)}</button>
                                                            </li>
                                                        ))}
                                                    </ul>
                                                </details>
                                            )}
                                            {errors.length === 0 && isDraft && (
                                                <p className="flex items-center gap-1.5 text-sm text-status-good"><CheckCircle2 className="size-4" />{t('sched.ready_to_publish')}</p>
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
                                </>
                            )}
                        </QueryState>
                    </>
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
            <DialogContent className="max-w-md">
                <DialogHeader><DialogTitle>{t('sched.new_plan')}</DialogTitle></DialogHeader>
                <form className="space-y-3" onSubmit={(e) => {
                    e.preventDefault();
                    onCreate({ name: name || undefined, rule: rule || undefined, direction: direction || undefined, based_on: keep && basedOn ? basedOn.id : undefined });
                }}>
                    <Field label={t('sched.name')}><Input value={name} maxLength={120} onChange={(e) => setName(e.target.value)} placeholder={t('sched.name_ph')} /></Field>
                    <Field label={t('sched.rule_label')}>
                        <NativeSelect className="w-full" value={rule} onChange={(e) => setRule(e.target.value as Rule | '')}>
                            <option value="">{t('sched.default_of', { v: t(`sched.rule.${defaults?.default_rule ?? 'edd'}`) })}</option>
                            {(['edd', 'priority', 'setup'] as Rule[]).map((r) => <option key={r} value={r}>{t(`sched.rule.${r}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <p className="text-xs text-muted-foreground">{t(`sched.rule_help.${rule || defaults?.default_rule || 'edd'}`)}</p>
                    <Field label={t('sched.direction_label')}>
                        <NativeSelect className="w-full" value={direction} onChange={(e) => setDirection(e.target.value as Direction | '')}>
                            <option value="">{t('sched.default_of', { v: t(`sched.direction.${defaults?.default_direction ?? 'forward'}`) })}</option>
                            {(['forward', 'backward'] as Direction[]).map((d) => <option key={d} value={d}>{t(`sched.direction.${d}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    {basedOn && (
                        <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={keep} onChange={(e) => setKeep(e.target.checked)} />{t('sched.keep_pins', { name: basedOn.name })}</label>
                    )}
                    <DialogFooter>
                        <Button type="button" variant="ghost" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" className="gap-2" disabled={pending}><Play className="size-4" />{pending ? t('sched.running') : t('sched.run')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

export default SchedulingPage;
