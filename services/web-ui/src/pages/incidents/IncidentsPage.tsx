import { useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Plus, ShieldAlert } from '@/components/icons';
import { incidentsApi, type Incident } from '@/api/incidents';
import { OrgPicker } from '@/components/assessment/common';
import { DeadlineTime, IncidentSeverity, IncidentStatusBadge, Significance } from '@/components/incidents/common';
import { NewIncidentDialog } from '@/components/incidents/NewIncidentDialog';
import { isOpen, useTimes } from '@/components/incidents/shared';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, SearchInput, Segmented, Toolbar } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { useNow } from '@/hooks/useNow';
import { formatCountdown, liveState, remainingSeconds } from '@/lib/incidents';

type Filter = 'open' | 'all' | 'closed';

/** The deadline that comes first is the row to act on: undated ones follow. */
const dueOrder = (r: Incident) => (r.next_deadline?.due_at ? Date.parse(r.next_deadline.due_at) : Number.MAX_SAFE_INTEGER);

/**
 * NIS2 incidents: the organization's incidents with the next reporting
 * deadline of each (24 h, 72 h, one month), counting down. Anybody of the
 * organization reports one; the incident team handles it.
 */
export default function IncidentsPage() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const { org } = useAssessmentOrg();
    const { short } = useTimes();
    const now = useNow();
    const [filter, setFilter] = useState<Filter>('open');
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
        // While a filter loads the rows stay; never those of another organization.
        placeholderData: (prev, q) => (q?.queryKey[2] === org ? prev : undefined),
    });
    // The figures are the plant's, not the filter's: they come from the list as it opens.
    const openList = useQuery({
        queryKey: ['nis2', 'list', org, 'open', false, ''],
        queryFn: () => incidentsApi.list(org as number, { status: 'open', drill: false }),
        enabled: !!org && !!me.data,
        refetchInterval: 60_000,
    });
    const rows = useMemo(() => {
        const all = list.data ?? [];
        return filter === 'open' ? [...all].sort((a, b) => dueOrder(a) - dueOrder(b)) : all;
    }, [list.data, filter]);
    if (!org) return <EmptyState className="rounded-lg border bg-card" icon={ShieldAlert} title={t('nis2.pick_org')} />;
    if (me.isError) return <EmptyState className="rounded-lg border bg-card" icon={ShieldAlert} title={t('nis2.no_access')} description={t('nis2.no_access_help')} />;

    const manager = !!me.data?.manager;
    const openRows = (openList.data ?? []).filter(isOpen);
    const overdue = openRows.filter((r) => r.next_deadline && liveState(r.next_deadline, now) === 'overdue').length;
    const nextDue = openRows.filter((r) => r.next_deadline?.due_at).sort((a, b) => dueOrder(a) - dueOrder(b))[0];
    const left = nextDue ? remainingSeconds(nextDue.next_deadline?.due_at, now) ?? 0 : null;
    const st = settings.data;
    const identityMissing = st && (!st.acn_code || !st.entity_type || !st.contact_email || !st.csirt_name);
    const filtered = filter !== 'open' || !!search;
    const none = <span className="text-muted-foreground">–</span>;

    return (
        <div className="space-y-6">
            <PageHeader title={t('nis2.title')} description={t('nis2.help')}
                secondaryActions={<><OrgPicker />
                    {manager && <Button variant="outline" asChild><Link to="/settings/modules/nis2">{t('nis2.settings_link')}</Link></Button>}
                </>}
                actions={<Button onClick={() => setCreating(true)}><Plus className="size-4" aria-hidden />{t('nis2.new')}</Button>} />
            {manager && identityMissing && (
                <Alert variant="warning"><AlertTriangle aria-hidden />
                    <AlertDescription>{t('nis2.identity_missing')} <Link to="/settings/modules/nis2" className="font-medium underline underline-offset-2">{t('nis2.identity_fix')}</Link></AlertDescription>
                </Alert>
            )}
            <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                <KpiTile label={t('nis2.kpi.next_deadline')} help={t('nis2.kpi.next_deadline_help')}
                    value={left === null ? none : left < 0 ? t('nis2.overdue_by', { time: formatCountdown(-left, i18n.language) }) : formatCountdown(left, i18n.language)}
                    tone={left === null ? undefined : left < 0 ? 'critical' : left < 6 * 3600 ? 'warning' : undefined}
                    period={nextDue?.number} />
                <KpiTile label={t('nis2.kpi.overdue')} value={String(overdue)} tone={overdue > 0 ? 'critical' : undefined} />
                <KpiTile label={t('nis2.kpi.open')} value={String(openRows.length)} />
                <KpiTile label={t('nis2.kpi.significant_open')} value={String(openRows.filter((r) => r.significant).length)} />
            </KpiGrid>
            <div className="space-y-3">
                <Toolbar>
                    <SearchInput value={search} onValueChange={setSearch} placeholder={t('nis2.search')} />
                    <Segmented<Filter> value={filter} onValueChange={setFilter} label={t('nis2.filter')}
                        options={(['open', 'all', 'closed'] as const).map((f) => ({ value: f, label: t(`nis2.filter_${f}`) }))} />
                    <FilterChip pressed={drills} onPressedChange={setDrills}>{t('nis2.show_drills')}</FilterChip>
                </Toolbar>
                <QueryState isLoading={list.isLoading || me.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                    <div className="overflow-hidden rounded-lg border bg-card">
                        {rows.length === 0 ? (
                            <EmptyState icon={ShieldAlert} title={t(filtered ? 'nis2.empty_filtered' : 'nis2.empty')} description={t(filtered ? 'nis2.empty_filtered_help' : 'nis2.empty_help')}
                                action={filtered
                                    ? <Button variant="outline" onClick={() => { setFilter('open'); setSearch(''); }}>{t('nis2.show_open')}</Button>
                                    : <Button variant="outline" onClick={() => setCreating(true)}><Plus className="size-4" aria-hidden />{t('nis2.new')}</Button>} />
                        ) : (
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('nis2.incident')}</TableHead>
                                    <TableHead>{t('nis2.next_deadline')}</TableHead>
                                    <TableHead>{t('nis2.status_label')}</TableHead>
                                    <TableHead>{t('nis2.severity_label')}</TableHead>
                                    <TableHead>{t('nis2.significance')}</TableHead>
                                    <TableHead>{t('nis2.detected_at')}</TableHead>
                                </TableRow></TableHeader>
                                <TableBody>{rows.map((r) => (
                                    <TableRow key={r.id} className="cursor-pointer" onClick={() => navigate(`/incidents/${r.id}`)}>
                                        <TableCell className="sm:min-w-72"><div className="min-w-0">
                                            <Link to={`/incidents/${r.id}`} className="font-medium hover:underline" onClick={(e) => e.stopPropagation()}>{r.title}</Link>
                                            <span className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
                                                {r.number}
                                                {r.drill && <Badge variant="outline">{t('nis2.drill')}</Badge>}
                                                {r.source === 'alarm' && <span>{t('nis2.from_alarm')}</span>}
                                            </span>
                                        </div></TableCell>
                                        <TableCell>
                                            {r.next_deadline ? (<div className="min-w-0">
                                                <DeadlineTime d={r.next_deadline} now={now} />
                                                <span className="block text-xs text-muted-foreground">{t(`nis2.stage.${r.next_deadline.stage}`)}</span>
                                            </div>) : none}
                                        </TableCell>
                                        <TableCell><IncidentStatusBadge status={r.status} /></TableCell>
                                        <TableCell><IncidentSeverity severity={r.severity} active={isOpen(r)} /></TableCell>
                                        <TableCell className="whitespace-nowrap"><Significance significant={r.significant} /></TableCell>
                                        <TableCell className="whitespace-nowrap">{short(r.detected_at)}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table>
                        )}
                    </div>
                </QueryState>
            </div>
            <NewIncidentDialog org={org} open={creating} onOpenChange={setCreating} manager={manager} onCreated={(x) => navigate(`/incidents/${x.id}`)} />
        </div>
    );
}
