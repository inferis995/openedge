import { useCallback, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Code2, History, Pencil, Plus, Search, Trash2, Wand2, Workflow, X } from '@/components/icons';

import {
    ActionType, ActionWhen, formatMs, parseDuration, Rule, RuleAction, RuleRequest, rulesApi, RuleStateName,
} from '@/api/calc';
import { tagsApi } from '@/api/tags';
import { webhooksApi } from '@/api/webhooks';
import { automationApi } from '@/api/automation';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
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
import { RuleBuilder } from '@/components/calc/ExpressionBuilder';
import type { StatusTone } from '@/lib/status';

const STATE_TONE: Record<RuleStateName, StatusTone> = {
    inactive: 'neutral',
    pending: 'warning',
    active: 'critical',
    cleared: 'good',
};

const CHANNELS = ['email', 'telegram', 'slack', 'teams', 'pagerduty'];

const formatTime = (iso: string | null) =>
    iso ? new Date(iso).toLocaleString(i18n.language, { hour: '2-digit', minute: '2-digit', second: '2-digit', day: '2-digit', month: '2-digit' }) : '—';

/** A tag chosen from the organization's, by search. */
function TagPicker({ value, onChange }: { value?: number; onChange: (id: number) => void }) {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    const [q, setQ] = useState('');
    const { data: tags = [] } = useQuery({ queryKey: ['tags', 'with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
    const selected = tags.find((tg) => tg.id === value);
    const shown = useMemo(() => {
        const s = q.trim().toLowerCase();
        return tags.filter((tg) => !s || (tg.alias ?? '').toLowerCase().includes(s) || String(tg.id) === s).slice(0, 100);
    }, [tags, q]);
    return (
        <Popover open={open} onOpenChange={setOpen}>
            <PopoverTrigger asChild>
                <Button type="button" variant="outline" className="w-full justify-start font-normal truncate">
                    {selected ? `${selected.alias || selected.code} (t${selected.id})` : value ? `t${value}` : t('rulesPage.choose_tag')}
                </Button>
            </PopoverTrigger>
            <PopoverContent className="w-[360px] p-2" align="start">
                <div className="relative mb-2">
                    <Search size={16} className="absolute left-2 top-3 text-muted-foreground" />
                    <Input autoFocus className="pl-7" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('calcPage.search_tag')} />
                </div>
                <div className="max-h-64 overflow-y-auto">
                    {shown.map((tg) => (
                        <button key={tg.id} type="button" className="flex w-full justify-between rounded px-2 py-1.5 text-left text-sm hover:bg-accent"
                            onClick={() => { onChange(tg.id); setOpen(false); setQ(''); }}>
                            <span className="truncate">{tg.alias || tg.code}
                                <span className="ml-2 text-xs text-muted-foreground">{tg.gateway_name} · {tg.driver_type}</span>
                            </span>
                            <span className="font-mono text-xs text-muted-foreground">t{tg.id}</span>
                        </button>
                    ))}
                </div>
            </PopoverContent>
        </Popover>
    );
}

interface Draft {
    name: string;
    description: string;
    condition: string;
    clear_condition: string;
    forText: string;
    clearForText: string;
    throttleText: string;
    severity: string;
    enabled: boolean;
    actions: RuleAction[];
}

const emptyDraft: Draft = {
    name: '', description: '', condition: '', clear_condition: '', forText: '0', clearForText: '0', throttleText: '0',
    severity: 'warning', enabled: true, actions: [],
};

function actionSummary(a: RuleAction): string {
    const t = i18n.t.bind(i18n);
    switch (a.type) {
        case 'write': return t('rulesPage.summary_write', { tag: a.tag_id, value: String(a.value) });
        case 'alarm': return t('rulesPage.summary_alarm', { tag: a.tag_id, severity: a.severity || '' });
        case 'notify': return t('rulesPage.summary_notify', { channels: (a.channels ?? []).join(', ') || t('rulesPage.all_channels') });
        case 'webhook': return t('rulesPage.summary_webhook', { id: a.webhook_id || t('rulesPage.all_webhooks') });
        case 'scene': return t(a.value === false ? 'rulesPage.summary_scene_off' : 'rulesPage.summary_scene', { id: a.scene_id });
    }
    return a.type;
}

const RulesPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const orgId = useNavigationStore((s) => s.selectedOrgId) ?? useAuthStore.getState().user?.org_id ?? null;
    const { data: list = [], isLoading, error: listError, refetch } = useQuery({ queryKey: ['rules'], queryFn: rulesApi.list, refetchInterval: 5000 });
    const { data: webhooks = [] } = useQuery({
        queryKey: ['webhooks', orgId],
        queryFn: () => webhooksApi.list(Number(orgId)),
        enabled: !!orgId && isAdmin,
    });

    const [open, setOpen] = useState(false);
    const [editing, setEditing] = useState<Rule | null>(null);
    const { data: scenes = [] } = useQuery({
        queryKey: ['automation-scenes', orgId],
        queryFn: automationApi.scenes,
        enabled: !!orgId && open,
        retry: false,
    });
    const [draft, setDraft] = useState<Draft>(emptyDraft);
    const [condOk, setCondOk] = useState(false);
    const [clearOk, setClearOk] = useState(true);
    const [eventsFor, setEventsFor] = useState<Rule | null>(null);
    // New rules open on the guided builder, saved ones on their condition.
    const [condTab, setCondTab] = useState<'builder' | 'expression'>('builder');
    const set = <K extends keyof Draft>(k: K, v: Draft[K]) => setDraft((d) => ({ ...d, [k]: v }));
    const setAction = (i: number, patch: Partial<RuleAction>) =>
        setDraft((d) => ({ ...d, actions: d.actions.map((a, j) => (j === i ? { ...a, ...patch } : a)) }));

    const openCreate = () => {
        setEditing(null);
        setDraft(emptyDraft);
        setClearOk(true);
        setCondTab('builder');
        setOpen(true);
    };
    const openEdit = (r: Rule) => {
        setEditing(r);
        setDraft({
            name: r.name, description: r.description, condition: r.condition, clear_condition: r.clear_condition,
            forText: formatMs(r.for_ms).replace(/ /g, ''), clearForText: formatMs(r.clear_for_ms).replace(/ /g, ''),
            throttleText: formatMs(r.throttle_ms).replace(/ /g, ''), severity: r.severity, enabled: r.enabled,
            actions: r.actions.map((a) => ({ ...a })),
        });
        setClearOk(true);
        setCondTab('expression');
        setOpen(true);
    };

    const forMs = parseDuration(draft.forText);
    const clearForMs = parseDuration(draft.clearForText);
    const throttleMs = parseDuration(draft.throttleText);
    const actionsValid = draft.actions.every((a) =>
        (a.type !== 'write' || (a.tag_id && a.value !== undefined && a.value !== null && !Number.isNaN(a.value)))
        && (a.type !== 'alarm' || a.tag_id)
        && (a.type !== 'scene' || a.scene_id));
    const valid = draft.name.trim() !== '' && draft.condition.trim() !== '' && condOk
        && (draft.clear_condition.trim() === '' || clearOk)
        && forMs !== null && clearForMs !== null && throttleMs !== null && actionsValid;

    const testCond = useCallback(async (expr: string) => (await rulesApi.test(expr)).condition, []);

    const save = useMutation({
        mutationFn: async () => {
            const body: RuleRequest = {
                name: draft.name.trim(), description: draft.description, condition: draft.condition,
                clear_condition: draft.clear_condition, for_ms: forMs ?? 0, clear_for_ms: clearForMs ?? 0,
                throttle_ms: throttleMs ?? 0, severity: draft.severity, enabled: draft.enabled, actions: draft.actions,
            };
            return editing ? rulesApi.update(editing.id, body) : rulesApi.create(body);
        },
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['rules'] });
            showApiSuccess(t('rulesPage.saved'));
            setOpen(false);
        },
        onError: (e) => showApiError(e, t('rulesPage.save_failed')),
    });
    const remove = useMutation({
        mutationFn: (id: number) => rulesApi.remove(id),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['rules'] });
            showApiSuccess(t('rulesPage.deleted'));
        },
        onError: (e) => showApiError(e, t('rulesPage.delete_failed')),
    });
    const { data: events = [] } = useQuery({
        queryKey: ['rule-events', eventsFor?.id],
        queryFn: () => rulesApi.events(eventsFor?.id ?? 0),
        enabled: eventsFor !== null,
        refetchInterval: 5000,
    });

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('rulesPage.title')}
                icon={Workflow}
                description={t('rulesPage.subtitle')}
                actions={isAdmin && (
                    <Button onClick={openCreate} className="gap-2" data-testid="rule-new"><Plus size={16} aria-hidden /> {t('rulesPage.new')}</Button>
                )}
            />

            {isLoading ? <PageSkeleton /> : listError ? (
                <ErrorState title={t('coreTables.rules.load_error')} error={listError} onRetry={() => void refetch()} />
            ) : list.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={Workflow} title={t('coreTables.rules.empty_title')} description={t('coreTables.rules.empty_desc')}
                        action={isAdmin ? (
                            <Button onClick={openCreate} className="gap-2"><Wand2 size={16} aria-hidden /> {t('coreTables.rules.empty_cta')}</Button>
                        ) : undefined} />
                </div>
            ) : (

            <div className="rounded-md border bg-card overflow-x-auto">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('rulesPage.name')}</TableHead>
                            <TableHead>{t('rulesPage.state')}</TableHead>
                            <TableHead>{t('rulesPage.condition')}</TableHead>
                            <TableHead>{t('rulesPage.actions')}</TableHead>
                            <TableHead>{t('calcPage.last_eval')}</TableHead>
                            <TableHead className="text-right">{t('common.actions')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {list.map((r) => (
                            <TableRow key={r.id}>
                                <TableCell className="font-semibold">{r.name}
                                    {r.description && <div className="text-xs font-normal text-muted-foreground">{r.description}</div>}
                                </TableCell>
                                <TableCell>
                                    {r.enabled
                                        ? <StatusBadge tone={STATE_TONE[r.state.state]} pulse={r.state.state === 'active'}>{t(`rulesPage.state_${r.state.state}`)}</StatusBadge>
                                        : <StatusBadge tone="neutral">{t('calcPage.disabled')}</StatusBadge>}
                                    {r.state.since && <div className="text-xs text-muted-foreground mt-1">{formatTime(r.state.since)}</div>}
                                </TableCell>
                                <TableCell className="max-w-[300px]">
                                    <code className="text-xs break-all">{r.condition}</code>
                                    {r.for_ms > 0 && <span className="text-xs text-muted-foreground"> {t('rulesPage.for', { d: formatMs(r.for_ms) })}</span>}
                                    {r.clear_condition && <div className="text-xs text-muted-foreground">{t('rulesPage.clears_when')} <code>{r.clear_condition}</code></div>}
                                    {r.state.last_error && <div className="text-xs text-status-critical mt-1">{r.state.last_error}</div>}
                                </TableCell>
                                <TableCell className="text-xs">
                                    {r.actions.length === 0 ? '—' : r.actions.map((a, i) => <div key={i}>{actionSummary(a)}</div>)}
                                </TableCell>
                                <TableCell className="text-xs font-mono">{formatTime(r.state.last_eval_at)}</TableCell>
                                <TableCell className="text-right">
                                    <RowActions label={r.name} actions={[
                                        { id: 'events', label: t('rulesPage.events'), icon: History, onSelect: () => setEventsFor(r) },
                                        ...(isAdmin ? [
                                            { id: 'edit', label: t('common.edit'), icon: Pencil, primary: true, onSelect: () => openEdit(r) },
                                            { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true,
                                                onSelect: async () => {
                                                    if (await confirmAction({ title: i18n.t('ask.delete_named', { name: r.name }), destructive: true })) {
                                                        remove.mutate(r.id);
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
                <DialogContent className="max-w-3xl max-h-[90vh] overflow-y-auto">
                    <DialogHeader>
                        <DialogTitle>{editing ? t('rulesPage.edit_title') : t('rulesPage.new_title')}</DialogTitle>
                        <DialogDescription>{t('rulesPage.dialog_desc')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-4 py-2">
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                            <div className="grid gap-1">
                                <Label htmlFor="rule-name">{t('rulesPage.name')}</Label>
                                <Input id="rule-name" value={draft.name} onChange={(e) => set('name', e.target.value)} placeholder={t('coreTables.rules.name_ph')} />
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('rulesPage.severity')}</Label>
                                <Select value={draft.severity} onValueChange={(v) => set('severity', v)}>
                                    <SelectTrigger><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        {['info', 'warning', 'critical'].map((s) => <SelectItem key={s} value={s}>{t(`rulesPage.severity_${s}`)}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </div>
                        </div>
                        <Tabs value={condTab} onValueChange={(v) => setCondTab(v as 'builder' | 'expression')}>
                            <TabsList>
                                <TabsTrigger value="builder" className="gap-1.5" data-testid="builder-tab"><Wand2 size={16} aria-hidden /> {t('exprBuilder.tab_builder')}</TabsTrigger>
                                <TabsTrigger value="expression" className="gap-1.5"><Code2 size={16} aria-hidden /> {t('exprBuilder.tab_expression')}</TabsTrigger>
                            </TabsList>
                            <TabsContent value="builder" className="pt-2">
                                <RuleBuilder test={testCond} onApply={(r) => {
                                    setDraft((d) => ({ ...d, condition: r.condition, clear_condition: r.clearCondition || d.clear_condition, forText: r.forText }));
                                    setCondTab('expression');
                                }} />
                            </TabsContent>
                            <TabsContent value="expression" className="pt-2">
                            <div className="grid gap-1">
                                <Label htmlFor="rule-cond">{t('rulesPage.condition')}</Label>
                                <ExpressionEditor id="rule-cond" value={draft.condition} onChange={(v) => set('condition', v)}
                                    test={testCond} onResult={setCondOk} rows={2} scope="rule-cond" placeholder="temperatura > 80" />
                            </div>
                            </TabsContent>
                        </Tabs>
                        <div className="grid gap-1">
                            <Label htmlFor="rule-clear">{t('rulesPage.clear_condition')}</Label>
                            <ExpressionEditor id="rule-clear" value={draft.clear_condition} onChange={(v) => set('clear_condition', v)}
                                test={testCond} onResult={setClearOk} rows={1} scope="rule-clear"
                                placeholder="temperatura < 75" />
                            <p className="text-xs text-muted-foreground">{t('rulesPage.clear_help')}</p>
                        </div>
                        <div className="grid grid-cols-3 gap-3">
                            {([['forText', 'rulesPage.for_label', forMs], ['clearForText', 'rulesPage.clear_for_label', clearForMs],
                                ['throttleText', 'rulesPage.throttle_label', throttleMs]] as const).map(([k, label, parsed]) => (
                                <div key={k} className="grid gap-1">
                                    <Label htmlFor={`rule-${k}`}>{t(label)}</Label>
                                    <Input id={`rule-${k}`} value={draft[k]} placeholder="5m" className={parsed === null ? 'border-destructive' : ''} aria-invalid={parsed === null}
                                        onChange={(e) => set(k, e.target.value)} />
                                </div>
                            ))}
                        </div>
                        <div className="grid gap-2">
                            <div className="flex items-center justify-between">
                                <Label>{t('rulesPage.actions')}</Label>
                                <Button type="button" variant="outline" size="sm" className="gap-1"
                                    onClick={() => set('actions', [...draft.actions, { type: 'alarm', severity: draft.severity }])}>
                                    <Plus size={16} /> {t('rulesPage.add_action')}
                                </Button>
                            </div>
                            {draft.actions.length === 0 && <p className="text-xs text-muted-foreground">{t('rulesPage.no_actions')}</p>}
                            {draft.actions.map((a, i) => (
                                <div key={i} className="grid gap-2 rounded-md border p-3">
                                    <div className="flex items-center gap-2">
                                        <Select value={a.type} onValueChange={(v) => setAction(i, { type: v as ActionType, ...(v === 'scene' ? { value: undefined } : {}) })}>
                                            <SelectTrigger className="w-44"><SelectValue /></SelectTrigger>
                                            <SelectContent>
                                                {(['alarm', 'write', 'notify', 'webhook', 'scene'] as ActionType[]).map((x) =>
                                                    <SelectItem key={x} value={x}>{t(`rulesPage.action_${x}`)}</SelectItem>)}
                                            </SelectContent>
                                        </Select>
                                        {a.type !== 'alarm' && (
                                            <Select value={a.when ?? 'active'} onValueChange={(v) => setAction(i, { when: v as ActionWhen })}>
                                                <SelectTrigger className="w-44"><SelectValue /></SelectTrigger>
                                                <SelectContent>
                                                    {(['active', 'cleared', 'both'] as ActionWhen[]).map((x) =>
                                                        <SelectItem key={x} value={x}>{t(`rulesPage.when_${x}`)}</SelectItem>)}
                                                </SelectContent>
                                            </Select>
                                        )}
                                        <Button type="button" variant="ghost" size="icon" className="ml-auto h-8 w-8" title={t('common.delete')}
                                            onClick={() => set('actions', draft.actions.filter((_, j) => j !== i))}><X size={16} /></Button>
                                    </div>
                                    {(a.type === 'write' || a.type === 'alarm') && (
                                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                            <div className="grid gap-1">
                                                <Label className="text-xs">{a.type === 'write' ? t('rulesPage.write_tag') : t('rulesPage.alarm_tag')}</Label>
                                                <TagPicker value={a.tag_id} onChange={(id) => setAction(i, { tag_id: id })} />
                                            </div>
                                            {a.type === 'write' && (
                                                <div className="grid gap-1">
                                                    <Label className="text-xs">{t('rulesPage.write_value')}</Label>
                                                    <Input type="number" value={typeof a.value === 'number' ? a.value : ''}
                                                        onChange={(e) => setAction(i, { value: e.target.value === '' ? undefined : Number(e.target.value) })} />
                                                </div>
                                            )}
                                        </div>
                                    )}
                                    {(a.type === 'alarm' || a.type === 'notify') && (
                                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                            <div className="grid gap-1">
                                                <Label className="text-xs">{t('rulesPage.message')}</Label>
                                                <Input value={a.message ?? ''} placeholder={draft.name} onChange={(e) => setAction(i, { message: e.target.value })} />
                                            </div>
                                            <div className="grid gap-1">
                                                <Label className="text-xs">{t('rulesPage.severity')}</Label>
                                                <Select value={a.severity || draft.severity} onValueChange={(v) => setAction(i, { severity: v })}>
                                                    <SelectTrigger><SelectValue /></SelectTrigger>
                                                    <SelectContent>
                                                        {['info', 'warning', 'critical'].map((s) => <SelectItem key={s} value={s}>{t(`rulesPage.severity_${s}`)}</SelectItem>)}
                                                    </SelectContent>
                                                </Select>
                                            </div>
                                        </div>
                                    )}
                                    {a.type === 'notify' && (
                                        <div className="flex flex-wrap gap-3 text-sm">
                                            {CHANNELS.map((ch) => (
                                                <label key={ch} className="flex items-center gap-1">
                                                    <input type="checkbox" checked={(a.channels ?? []).includes(ch)}
                                                        onChange={(e) => setAction(i, {
                                                            channels: e.target.checked ? [...(a.channels ?? []), ch] : (a.channels ?? []).filter((x) => x !== ch),
                                                        })} />
                                                    {ch}
                                                </label>
                                            ))}
                                            <span className="text-xs text-muted-foreground">{t('rulesPage.channels_help')}</span>
                                        </div>
                                    )}
                                    {a.type === 'scene' && (
                                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                            <Select value={a.scene_id ? String(a.scene_id) : ''} onValueChange={(v) => setAction(i, { scene_id: Number(v) })}>
                                                <SelectTrigger><SelectValue placeholder={t('rulesPage.choose_scene')} /></SelectTrigger>
                                                <SelectContent>
                                                    {scenes.map((sc) => <SelectItem key={sc.id} value={String(sc.id)}>{sc.name}</SelectItem>)}
                                                </SelectContent>
                                            </Select>
                                            <Select value={a.value === false ? 'off' : 'on'} onValueChange={(v) => setAction(i, { value: v === 'off' ? false : undefined })}>
                                                <SelectTrigger><SelectValue /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="on">{t('rulesPage.scene_activate')}</SelectItem>
                                                    <SelectItem value="off">{t('rulesPage.scene_deactivate')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                    )}
                                    {a.type === 'webhook' && (
                                        <Select value={String(a.webhook_id ?? 0)} onValueChange={(v) => setAction(i, { webhook_id: Number(v) || undefined })}>
                                            <SelectTrigger><SelectValue /></SelectTrigger>
                                            <SelectContent>
                                                <SelectItem value="0">{t('rulesPage.all_webhooks')}</SelectItem>
                                                {webhooks.map((w) => <SelectItem key={w.id} value={String(w.id)}>{w.url}</SelectItem>)}
                                            </SelectContent>
                                        </Select>
                                    )}
                                </div>
                            ))}
                        </div>
                        <div className="grid gap-1">
                            <Label htmlFor="rule-desc">{t('calcPage.description')}</Label>
                            <Input id="rule-desc" value={draft.description} onChange={(e) => set('description', e.target.value)} />
                        </div>
                        <label className="flex items-center gap-2 text-sm">
                            <Switch checked={draft.enabled} onCheckedChange={(v) => set('enabled', v)} /> {t('calcPage.enabled')}
                        </label>
                    </div>
                    <DialogFooter>
                        <Button onClick={() => save.mutate()} disabled={!valid || save.isPending}>
                            {save.isPending ? t('calcPage.saving') : editing ? t('common.save') : t('common.create')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={eventsFor !== null} onOpenChange={(o) => !o && setEventsFor(null)}>
                <DialogContent className="max-w-2xl max-h-[80vh] overflow-y-auto">
                    <DialogHeader>
                        <DialogTitle>{t('rulesPage.events_of', { name: eventsFor?.name ?? '' })}</DialogTitle>
                        <DialogDescription>{t('rulesPage.events_desc')}</DialogDescription>
                    </DialogHeader>
                    {events.length === 0 ? <p className="text-sm text-muted-foreground">{t('rulesPage.no_events')}</p> : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('rulesPage.when')}</TableHead>
                                    <TableHead>{t('rulesPage.transition')}</TableHead>
                                    <TableHead>{t('rulesPage.outcome')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {events.map((e) => (
                                    <TableRow key={e.id}>
                                        <TableCell className="text-xs font-mono">{formatTime(e.at)}</TableCell>
                                        <TableCell className="text-xs">{t(`rulesPage.state_${e.from}`)} → {t(`rulesPage.state_${e.to}`)}</TableCell>
                                        <TableCell className="text-xs">
                                            {(e.outcome ?? []).map((o, i) => (
                                                <div key={i} className={o.ok ? '' : 'text-status-critical'}>{o.type}: {o.detail}</div>
                                            ))}
                                            {!e.handled_at && e.to !== 'pending' && e.to !== 'inactive' && <span className="text-muted-foreground">…</span>}
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default RulesPage;
