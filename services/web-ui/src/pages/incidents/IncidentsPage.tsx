import { useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Plus, Settings2, ShieldAlert } from 'lucide-react';
import { incidentsApi, type Incident, type IncidentInput, type Severity } from '@/api/incidents';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Label } from '@/components/ui/label';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { DeadlineBadge, IncidentStatusBadge, SeverityBadge, SignificanceBadge } from '@/components/incidents/common';
import { useNow } from '@/hooks/useNow';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { showApiError } from '@/lib/api-error-handler';
import { formatCountdown, fromLocalInput, liveState, remainingSeconds, toLocalInput } from '@/lib/incidents';

const SEVERITIES: Severity[] = ['low', 'medium', 'high', 'critical'];

/**
 * NIS2 incidents: the organization's incidents with the next reporting
 * deadline of each (24 h, 72 h, one month), counting down. Anybody of the
 * organization reports one; the incident team handles it.
 */
export default function IncidentsPage() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const { org } = useAssessmentOrg();
    const now = useNow();
    const [filter, setFilter] = useState<'open' | 'all' | 'closed'>('open');
    const [drills, setDrills] = useState(false);
    const [search, setSearch] = useState('');
    const [creating, setCreating] = useState(false);
    const me = useQuery({ queryKey: ['nis2', 'me', org], queryFn: () => incidentsApi.me(org as number), enabled: !!org, retry: false });
    const settings = useQuery({ queryKey: ['nis2', 'settings', org], queryFn: () => incidentsApi.settings(org as number), enabled: !!org && !!me.data });
    const list = useQuery({
        queryKey: ['nis2', 'list', org, filter, drills, search],
        queryFn: () => incidentsApi.list(org as number, {
            status: filter === 'open' ? 'open' : filter === 'closed' ? 'closed,dismissed' : undefined, drill: drills ? undefined : false, q: search || undefined,
        }),
        enabled: !!org && !!me.data,
        refetchInterval: 60_000,
    });
    const rows: Incident[] = useMemo(() => list.data ?? [], [list.data]);
    if (!org) return <p className="p-6 text-muted-foreground">{t('nis2.pick_org')}</p>;
    if (me.isError) return <EmptyState icon={ShieldAlert} title={t('nis2.no_access')} description={t('nis2.no_access_help')} />;

    const manager = !!me.data?.manager;
    const openRows = rows.filter((r) => r.status !== 'closed' && r.status !== 'dismissed');
    const overdue = openRows.filter((r) => r.next_deadline && liveState(r.next_deadline, now) === 'overdue');
    const nextDue = openRows.flatMap((r) => (r.next_deadline?.due_at ? [r.next_deadline] : []))
        .sort((a, b) => Date.parse(a.due_at ?? '') - Date.parse(b.due_at ?? ''))[0];
    const st = settings.data;
    const identityMissing = st && (!st.acn_code || !st.entity_type || !st.contact_email || !st.csirt_name);
    const fmt = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'short', timeStyle: 'short' });

    return (
        <div className="space-y-4">
            <PageHeader title={t('nis2.title')} icon={ShieldAlert} description={t('nis2.help')}
                secondaryActions={<div className="flex items-center gap-2"><OrgPicker />
                    {manager && <Button variant="outline" size="sm" asChild><Link to="/settings/modules/nis2"><Settings2 className="mr-1 size-4" aria-hidden />{t('nis2.settings_link')}</Link></Button>}
                </div>}
                actions={<Button onClick={() => setCreating(true)}><Plus className="mr-1 size-4" aria-hidden />{t('nis2.new')}</Button>} />
            {manager && identityMissing && (
                <div role="status" className="flex items-start gap-2 rounded-md border border-status-warning/40 bg-status-warning/10 p-3 text-sm">
                    <AlertTriangle className="mt-0.5 size-4 shrink-0 text-status-warning" aria-hidden />
                    <span>{t('nis2.identity_missing')} <Link to="/settings/modules/nis2" className="font-medium underline">{t('nis2.identity_fix')}</Link></span>
                </div>
            )}
            <KpiGrid>
                <KpiTile label={t('nis2.kpi.open')} value={String(openRows.filter((r) => !r.drill).length)} />
                <KpiTile label={t('nis2.kpi.significant_open')} value={String(openRows.filter((r) => !r.drill && r.significant).length)} />
                <KpiTile label={t('nis2.kpi.overdue')} value={String(overdue.length)} tone={overdue.length > 0 ? 'critical' : undefined} />
                <KpiTile label={t('nis2.kpi.next_deadline')} help={t('nis2.kpi.next_deadline_help')}
                    value={nextDue ? formatCountdown(remainingSeconds(nextDue.due_at, now) ?? 0, i18n.language) : '—'}
                    tone={nextDue && (remainingSeconds(nextDue.due_at, now) ?? 0) < 6 * 3600 ? 'critical' : undefined}
                    period={nextDue ? t(`nis2.stage.${nextDue.stage}`) : undefined} />
            </KpiGrid>
            <div className="flex flex-wrap items-center gap-3">
                <div role="group" aria-label={t('nis2.filter')} className="inline-flex rounded-md border p-0.5">
                    {(['open', 'all', 'closed'] as const).map((f) => (
                        <Button key={f} size="sm" variant={filter === f ? 'secondary' : 'ghost'} aria-pressed={filter === f} onClick={() => setFilter(f)}>
                            {t(`nis2.filter_${f}`)}
                        </Button>
                    ))}
                </div>
                <label className="flex min-h-9 items-center gap-2 text-sm"><input type="checkbox" checked={drills} onChange={(e) => setDrills(e.target.checked)} />{t('nis2.show_drills')}</label>
                <Input className="ml-auto w-64" value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t('nis2.search')} aria-label={t('nis2.search')} />
            </div>
            <QueryState isLoading={list.isLoading || me.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? <EmptyState icon={ShieldAlert} title={t('nis2.empty')} description={t('nis2.empty_help')} /> : (
                    <div className="overflow-x-auto rounded-md border">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('nis2.incident')}</TableHead>
                                <TableHead>{t('nis2.status_label')}</TableHead>
                                <TableHead>{t('nis2.severity_label')}</TableHead>
                                <TableHead>{t('nis2.significance')}</TableHead>
                                <TableHead>{t('nis2.next_deadline')}</TableHead>
                                <TableHead className="hidden md:table-cell">{t('nis2.detected_at')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>{rows.map((r) => (
                                <TableRow key={r.id} className="cursor-pointer" onClick={() => navigate(`/incidents/${r.id}`)}>
                                    <TableCell className="min-w-72">
                                        <Link to={`/incidents/${r.id}`} className="font-medium hover:underline" onClick={(e) => e.stopPropagation()}>{r.number}</Link>
                                        {r.drill && <StatusBadge tone="info" className="ml-2">{t('nis2.drill')}</StatusBadge>}
                                        <div className="text-sm">{r.title}</div>
                                        {r.source === 'alarm' && <div className="text-xs text-muted-foreground">{t('nis2.from_alarm')}</div>}
                                    </TableCell>
                                    <TableCell><IncidentStatusBadge status={r.status} /></TableCell>
                                    <TableCell><SeverityBadge severity={r.severity} /></TableCell>
                                    <TableCell><SignificanceBadge significant={r.significant} /></TableCell>
                                    <TableCell>{r.next_deadline ? <DeadlineBadge d={r.next_deadline} now={now} /> : <span className="text-sm text-muted-foreground">—</span>}</TableCell>
                                    <TableCell className="hidden text-sm md:table-cell">{fmt.format(new Date(r.detected_at))}</TableCell>
                                </TableRow>
                            ))}</TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
            <NewIncidentDialog org={org} open={creating} onOpenChange={setCreating} manager={manager}
                onCreated={(x) => navigate(`/incidents/${x.id}`)} />
        </div>
    );
}

/** The form of a new incident: what is known now; the rest comes later. */
export function NewIncidentDialog({ org, open, onOpenChange, onCreated, manager }: {
    org: number; open: boolean; onOpenChange: (v: boolean) => void; onCreated: (x: Incident) => void; manager: boolean;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('it') ? 'it' : 'en';
    const meta = useQuery({ queryKey: ['nis2', 'meta', org], queryFn: () => incidentsApi.meta(org), enabled: open });
    const nowLocal = toLocalInput(new Date().toISOString());
    const [form, setForm] = useState({ title: '', description: '', severity: 'medium' as Severity, category: '', detected: nowLocal, aware: nowLocal, drill: false });
    const set = <K extends keyof typeof form>(k: K, v: (typeof form)[K]) => setForm((f) => ({ ...f, [k]: v }));
    const create = useMutation({
        mutationFn: () => {
            const body: IncidentInput = { title: form.title.trim(), description: form.description, severity: form.severity, drill: form.drill,
                detected_at: fromLocalInput(form.detected), aware_at: fromLocalInput(form.aware) };
            if (form.category) body.category = form.category;
            return incidentsApi.create(org, body);
        },
        onSuccess: (x) => { onOpenChange(false); onCreated(x); },
        onError: (e) => showApiError(e, t('nis2.create_failed')),
    });
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('nis2.new')}</DialogTitle>
                    <DialogDescription>{manager ? t('nis2.new_help') : t('nis2.new_help_member')}</DialogDescription>
                </DialogHeader>
                <form id="nis2-new" className="space-y-3" onSubmit={(e) => { e.preventDefault(); if (form.title.trim()) create.mutate(); }}>
                    <div className="space-y-1">
                        <Label htmlFor="nis2-title">{t('nis2.f.title')}</Label>
                        <Input id="nis2-title" required value={form.title} onChange={(e) => set('title', e.target.value)} placeholder={t('nis2.f.title_placeholder')} />
                    </div>
                    <div className="space-y-1">
                        <Label htmlFor="nis2-desc">{t('nis2.f.description')}</Label>
                        <Textarea id="nis2-desc" rows={3} value={form.description} onChange={(e) => set('description', e.target.value)} />
                    </div>
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="space-y-1">
                            <Label htmlFor="nis2-sev">{t('nis2.severity_label')}</Label>
                            <select id="nis2-sev" className="h-9 w-full rounded-md border border-input bg-background px-2 text-sm" value={form.severity}
                                onChange={(e) => set('severity', e.target.value as Severity)}>
                                {SEVERITIES.map((s) => <option key={s} value={s}>{t(`nis2.severity.${s}`)}</option>)}
                            </select>
                        </div>
                        <div className="space-y-1">
                            <Label htmlFor="nis2-cat">{t('nis2.f.category')}</Label>
                            <select id="nis2-cat" className="h-9 w-full rounded-md border border-input bg-background px-2 text-sm" value={form.category}
                                onChange={(e) => set('category', e.target.value)}>
                                <option value="">{t('nis2.f.category_unknown')}</option>
                                {(meta.data?.taxonomy.categories ?? []).map((c) => <option key={c.key} value={c.key}>{c.name[lang]}</option>)}
                            </select>
                        </div>
                        <div className="space-y-1">
                            <Label htmlFor="nis2-det">{t('nis2.detected_at')}</Label>
                            <Input id="nis2-det" type="datetime-local" value={form.detected} onChange={(e) => set('detected', e.target.value)} />
                        </div>
                        <div className="space-y-1">
                            <Label htmlFor="nis2-aware">{t('nis2.aware_at')}</Label>
                            <Input id="nis2-aware" type="datetime-local" value={form.aware} onChange={(e) => set('aware', e.target.value)} />
                        </div>
                    </div>
                    <p className="text-xs text-muted-foreground">{t('nis2.aware_help')}</p>
                    <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={form.drill} onChange={(e) => set('drill', e.target.checked)} />{t('nis2.f.drill')}</label>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button type="submit" form="nis2-new" disabled={!form.title.trim() || create.isPending}>{t('nis2.create')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
