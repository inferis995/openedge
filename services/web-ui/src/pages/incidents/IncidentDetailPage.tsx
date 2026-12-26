import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Download, Info, ShieldAlert, Trash2 } from '@/components/icons';
import { incidentsApi, type IncidentInput, type IncidentStatus } from '@/api/incidents';
import { ActionsTab } from '@/components/incidents/ActionsTab';
import { IncidentSeverity, IncidentStatusBadge, Significance } from '@/components/incidents/common';
import { DetailsForm } from '@/components/incidents/DetailsForm';
import { EvidenceTab } from '@/components/incidents/EvidenceTab';
import { LessonsForm } from '@/components/incidents/LessonsForm';
import { NextReport, type GoTo, type IncidentTab } from '@/components/incidents/NextReport';
import { ReportsTab } from '@/components/incidents/ReportsTab';
import { isOpen, STATUSES } from '@/components/incidents/shared';
import { SignificanceForm } from '@/components/incidents/SignificanceForm';
import { StatusDialog } from '@/components/incidents/StatusDialog';
import { StoryTab } from '@/components/incidents/StoryTab';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { MoreActions } from '@/components/ui/more-actions';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { useNow } from '@/hooks/useNow';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';

const TABS: IncidentTab[] = ['timeline', 'reports', 'actions', 'evidence', 'details', 'significance', 'lessons'];

/**
 * One incident: the report to send now, with the time left and what it needs,
 * and the calendar of the others; then the story, the reports sent, the
 * response actions, the evidence, the record, the significance, the lessons.
 */
export default function IncidentDetailPage() {
    const { t } = useTranslation();
    const { id: idParam } = useParams();
    const id = Number(idParam);
    const navigate = useNavigate();
    const qc = useQueryClient();
    const { org } = useAssessmentOrg();
    const now = useNow(15_000);
    const me = useQuery({ queryKey: ['nis2', 'me', org], queryFn: () => incidentsApi.me(org as number), enabled: !!org, retry: false });
    const meta = useQuery({ queryKey: ['nis2', 'meta', org], queryFn: () => incidentsApi.meta(org as number), enabled: !!org && !!me.data });
    const inc = useQuery({ queryKey: ['nis2', 'incident', org, id], queryFn: () => incidentsApi.get(org as number, id), enabled: !!org && !!me.data && id > 0,
        refetchInterval: 60_000 });
    const [tab, setTab] = useState<IncidentTab>('timeline');
    const [statusNote, setStatusNote] = useState<{ to: IncidentStatus } | null>(null);
    const [confirmDelete, setConfirmDelete] = useState(false);
    const x = inc.data;
    const manager = !!me.data?.manager;
    const invalidate = () => void qc.invalidateQueries({ queryKey: ['nis2'] });
    const update = useMutation({
        mutationFn: (body: IncidentInput) => incidentsApi.update(org as number, id, body),
        onSuccess: () => { toast.success(t('common.saved')); invalidate(); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const remove = useMutation({
        mutationFn: () => incidentsApi.remove(org as number, id),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['nis2'], predicate: (q) => q.queryKey[3] !== id }); navigate('/incidents'); },
        onError: (e) => showApiError(e, t('nis2.delete_failed')),
    });
    // The tabs are below the fold: what completes a report is brought in sight.
    const goTo: GoTo = (to, field) => {
        setTab(to);
        window.setTimeout(() => {
            const el = (field && document.getElementById(field)) || document.getElementById('incident-tabs');
            el?.scrollIntoView?.({ block: field ? 'center' : 'start' });
            if (field) el?.focus({ preventScroll: true });
        }, 50);
    };
    if (!org) return <EmptyState className="rounded-lg border bg-card" icon={ShieldAlert} title={t('nis2.pick_org')} />;
    if (me.isError) return <EmptyState className="rounded-lg border bg-card" icon={ShieldAlert} title={t('nis2.no_access')} description={t('nis2.no_access_help')} />;
    return (
        <QueryState isLoading={inc.isLoading || me.isLoading || meta.isLoading} error={x ? undefined : (inc.error ?? meta.error)}
            onRetry={() => { void inc.refetch(); void meta.refetch(); }} skeleton="form">
            {x && meta.data && (
                <div className="space-y-6">
                    <PageHeader title={x.title} breadcrumbs={[{ label: t('nis2.title'), to: '/incidents' }, { label: x.number }]}
                        actions={<>
                            {manager && (
                                <label className="flex items-center gap-2 text-sm">
                                    <span className="text-muted-foreground">{t('nis2.status_label')}</span>
                                    <NativeSelect aria-label={t('nis2.status_label')} value={x.status} onChange={(e) => setStatusNote({ to: e.target.value as IncidentStatus })}>
                                        {STATUSES.map((s) => <option key={s} value={s}>{t(`nis2.status.${s}`)}</option>)}
                                    </NativeSelect>
                                </label>
                            )}
                            <MoreActions actions={[
                                { id: 'json', label: t('nis2.export_json'), icon: Download,
                                    onSelect: () => void incidentsApi.exportJson(org, id).then((b) => saveBlob(b, `${x.number.toLowerCase()}.json`)).catch((e) => showApiError(e)) },
                                manager && (x.reports ?? []).length === 0 && { id: 'delete', label: t('nis2.delete'), icon: Trash2, onSelect: () => setConfirmDelete(true), destructive: true, separatorBefore: true },
                            ]} />
                        </>}>
                        <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 pt-1 text-sm">
                            {!manager && <IncidentStatusBadge status={x.status} />}
                            <span className="flex items-center gap-1.5"><span className="text-muted-foreground">{t('nis2.severity_label')}</span><IncidentSeverity severity={x.severity} active={isOpen(x)} /></span>
                            <span className="flex items-center gap-1.5"><span className="text-muted-foreground">{t('nis2.significance')}</span><Significance significant={x.significant} /></span>
                            {x.drill && <Badge variant="outline">{t('nis2.drill')}</Badge>}
                            {x.source === 'alarm' && x.alarm_event_id && <Link className="font-medium text-primary hover:underline" to={`/alarms/${x.alarm_event_id}`}>{t('nis2.open_alarm')}</Link>}
                        </div>
                    </PageHeader>
                    {x.drill && <Alert variant="info"><Info aria-hidden /><AlertDescription>{t('nis2.drill_banner')}</AlertDescription></Alert>}
                    <NextReport org={org} x={x} now={now} manager={manager} meta={meta.data} goTo={goTo} onSent={invalidate} />
                    <Tabs id="incident-tabs" className="scroll-mt-4" value={tab} onValueChange={(v) => setTab(v as IncidentTab)}>
                        <TabsList>
                            {TABS.map((k) => <TabsTrigger key={k} value={k}>{t(`nis2.tab.${k}`)}</TabsTrigger>)}
                        </TabsList>
                        <TabsContent value="timeline"><StoryTab org={org} x={x} meta={meta.data} /></TabsContent>
                        <TabsContent value="reports"><ReportsTab org={org} x={x} manager={manager} onDone={invalidate} /></TabsContent>
                        <TabsContent value="actions"><ActionsTab org={org} x={x} manager={manager} me={me.data?.user_id ?? 0} /></TabsContent>
                        <TabsContent value="evidence"><EvidenceTab org={org} x={x} manager={manager} /></TabsContent>
                        <TabsContent value="details"><DetailsForm key={x.updated_at} org={org} x={x} meta={meta.data} manager={manager} onSave={(b) => update.mutate(b)} saving={update.isPending} /></TabsContent>
                        <TabsContent value="significance"><SignificanceForm key={x.updated_at} org={org} x={x} meta={meta.data} manager={manager} onDone={invalidate} /></TabsContent>
                        <TabsContent value="lessons"><LessonsForm key={x.updated_at} x={x} manager={manager} onSave={(b) => update.mutate(b)} saving={update.isPending} /></TabsContent>
                    </Tabs>
                    <StatusDialog key={statusNote?.to ?? 'none'} to={statusNote?.to ?? null} owed={x.deadlines.filter((d) => d.required && !d.submitted_at && d.state !== 'condition').map((d) => d.stage)} onClose={() => setStatusNote(null)}
                        onConfirm={(note) => { if (statusNote) update.mutate({ status: statusNote.to, note }); setStatusNote(null); }} />
                    <ConfirmDialog open={confirmDelete} onCancel={() => setConfirmDelete(false)} title={t('nis2.delete_title')} description={t('nis2.delete_help')}
                        confirmLabel={t('common.delete')} destructive onConfirm={() => { setConfirmDelete(false); remove.mutate(); }} />
                </div>
            )}
        </QueryState>
    );
}
