import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEEProfile } from '@/api/dashboard';
import { Download, Gauge, Pencil, Plus, RotateCw, Trash2 } from '@/components/icons';
import { AnalysisBar } from '@/components/oee/AnalysisBar';
import { OEEAlertRules } from '@/components/oee/OEEAlertRules';
import { OEEHierarchyView } from '@/components/oee/OEEHierarchyView';
import { OEEHistoryChart } from '@/components/oee/OEEHistoryChart';
import { OEELossPareto } from '@/components/oee/OEELossPareto';
import { OEEShiftMatrix } from '@/components/oee/OEEShiftMatrix';
import { ProfileEditor } from '@/components/oee/ProfileEditor';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { MoreActions } from '@/components/ui/more-actions';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { InfoTip } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { formatNumber, formatPercent, OEE_PERIODS, type OEEPeriodName } from '@/lib/oee';
import { useAuthStore } from '@/stores/useAuthStore';

const TABS = ['profiles', 'history', 'shifts', 'losses', 'alerts', 'sites'] as const;
type Tab = (typeof TABS)[number];

/** How the OEE of each line is worked out, and what it was: by the hour, by shift, by loss, by site. */
const OEEProfilesPage = () => {
    const { t, i18n } = useTranslation();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const [params, setParams] = useSearchParams();
    const tab: Tab = TABS.find((x) => x === params.get('tab')) ?? 'profiles';
    // null: a new one; undefined: the editor is closed.
    const [editing, setEditing] = useState<OEEProfile | null | undefined>(undefined);
    const profiles = useQuery({ queryKey: ['oee-profiles'], queryFn: oeeApi.listProfiles });
    const recompute = useRecompute();
    const list = profiles.data ?? [];
    const exportLines = () => {
        void oeeApi.exportCSV('profiles', { lang: i18n.language }).catch((e: unknown) => showApiError(e, t('oeeProfiles.export_failed')));
    };
    return (
        <div className="space-y-4">
            <SettingsPageHeader title={t('oeeProfiles.title')} description={t('oeeProfiles.subtitle')}
                actions={(
                    <>
                        <Button variant="outline" asChild><Link to="/tv/oee" target="_blank">{t('oeeProfiles.tv_mode')}</Link></Button>
                        {isAdmin && <Button onClick={() => setEditing(null)}><Plus size={16} /> {t('oeeProfiles.new_profile')}</Button>}
                        <MoreActions actions={[
                            list.length > 0 && { id: 'export', label: t('oeeProfiles.export_lines'), icon: Download, onSelect: exportLines },
                            isAdmin && list.length > 0 && { id: 'recompute', label: t('oeeProfiles.recompute'), icon: RotateCw, disabled: recompute.isPending, onSelect: recompute.ask },
                        ]} />
                    </>
                )}>
                <div className="flex items-center gap-1 text-xs text-muted-foreground">
                    {t('vx.oee.how')} <InfoTip label={t('vx.oee.how')}>{t('vx.oee_formula')}</InfoTip>
                </div>
            </SettingsPageHeader>
            <Tabs value={tab} onValueChange={(v) => setParams(v === 'profiles' ? {} : { tab: v }, { replace: true })}>
                <TabsList>
                    {TABS.map((x) => <TabsTrigger key={x} value={x}>{t(`oeeProfiles.tab_${x}`)}</TabsTrigger>)}
                </TabsList>
                <TabsContent value="profiles" className="mt-4">
                    {profiles.isPending ? <PageSkeleton variant="table" rows={3} />
                        : profiles.isError && !profiles.data ? <ErrorState title={t('oeeProfiles.load_error')} error={profiles.error} onRetry={() => void profiles.refetch()} />
                            : <Profiles list={list} edit={isAdmin ? setEditing : undefined} />}
                </TabsContent>
                {(['history', 'shifts', 'losses'] as const).map((x) => (
                    <TabsContent key={x} value={x} className="mt-4"><Analysis of={x} profiles={list} loading={profiles.isPending} /></TabsContent>
                ))}
                <TabsContent value="alerts" className="mt-4"><OEEAlertRules profiles={list} /></TabsContent>
                <TabsContent value="sites" className="mt-4"><OEEHierarchyView /></TabsContent>
            </Tabs>
            {editing !== undefined && <ProfileEditor profile={editing} onClose={() => setEditing(undefined)} />}
        </div>
    );
};

const RECOMPUTED_DAYS = 90;

/** Works the last months of the history out again, as after a change of a line, of the shifts or of the maintenance. */
function useRecompute() {
    const { t, i18n } = useTranslation();
    const queries = useQueryClient();
    const { mutate, isPending } = useMutation({
        mutationFn: () => oeeApi.recompute({ from: `today-${RECOMPUTED_DAYS - 1}d` }),
        onSuccess: (r) => {
            showApiSuccess(t('oeeProfiles.recomputed', { count: r.rows, n: formatNumber(r.rows, 0, i18n.language) }));
            for (const key of ['oee-history', 'oee-history-v2', 'oee-by-shift']) void queries.invalidateQueries({ queryKey: [key] });
        },
        onError: (e) => showApiError(e, t('oeeProfiles.recompute_failed')),
    });
    const ask = async () => {
        if (await confirmAction({ title: t('oeeProfiles.recompute_ask', { days: RECOMPUTED_DAYS }), description: t('oeeProfiles.recompute_desc'), confirmLabel: t('oeeProfiles.recompute') })) mutate();
    };
    return { isPending, ask: () => void ask() };
}

function Profiles({ list, edit }: { list: OEEProfile[]; edit?: (p: OEEProfile | null) => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const queries = useQueryClient();
    const remove = async (p: OEEProfile) => {
        if (!(await confirmAction({ title: t('ask.delete_named', { name: p.name }), description: t('oeeProfiles.delete_desc'), destructive: true }))) return;
        try {
            await oeeApi.deleteProfile(p.id);
            showApiSuccess(t('oeeProfiles.deleted'));
            for (const key of ['oee-profiles', 'oee-hierarchy', 'dashboard-overview']) void queries.invalidateQueries({ queryKey: [key] });
        } catch (e) {
            showApiError(e, t('oeeProfiles.delete_failed'));
        }
    };
    const measured = (p: OEEProfile) => [
        t(p.run_time_tag_id ? 'oeeProfiles.by_run_tag' : p.availability_mode === 'alarms' ? 'oeeProfiles.by_alarms_short' : 'oeeProfiles.by_values_short'),
        p.produced_tag_id && p.target_pieces_per_hour > 0 && t('oeeProfiles.by_pieces', { n: formatNumber(p.target_pieces_per_hour, Number.isInteger(p.target_pieces_per_hour) ? 0 : 1, lang) }),
        p.produced_tag_id && p.good_tag_id && t('oeeProfiles.by_good'),
    ].filter(Boolean).join(', ');
    if (list.length === 0) {
        return (
            <Card>
                <EmptyState icon={Gauge} title={t('oeeProfiles.empty')} description={t('oeeProfiles.empty_hint')}
                    action={edit && <Button onClick={() => edit(null)}><Plus size={16} /> {t('oeeProfiles.new_profile')}</Button>} />
            </Card>
        );
    }
    return (
        <Card>
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('oee.line')}</TableHead>
                        <TableHead>{t('oeeProfiles.measured_with')}</TableHead>
                        <TableHead>{t('oee.period')}</TableHead>
                        <TableHead className="text-right">{t('oeeProfiles.target')}</TableHead>
                        <TableHead>{t('oeeProfiles.status')}</TableHead>
                        {edit && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {list.map((p) => (
                        <TableRow key={p.id}>
                            <TableCell>
                                <div>
                                    <p className="font-medium">{p.name}</p>
                                    {(p.area_name || p.description) && <p className="text-xs text-muted-foreground">{[p.area_name, p.description].filter(Boolean).join(', ')}</p>}
                                </div>
                            </TableCell>
                            <TableCell>{measured(p)}</TableCell>
                            <TableCell className="whitespace-nowrap">{t('oeeProfiles.last_hours', { count: p.window_minutes / 60 })}</TableCell>
                            <TableCell className="text-right">{formatPercent(p.target_oee, Number.isInteger(p.target_oee) ? 0 : 1, lang)}</TableCell>
                            <TableCell><StatusBadge tone={p.enabled ? 'good' : 'neutral'}>{t(p.enabled ? 'oeeProfiles.on' : 'oeeProfiles.off')}</StatusBadge></TableCell>
                            {edit && (
                                <TableCell>
                                    <RowActions label={p.name} actions={[
                                        { id: 'edit', label: t('common.edit'), icon: Pencil, primary: true, onSelect: () => edit(p) },
                                        { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => void remove(p) },
                                    ]} />
                                </TableCell>
                            )}
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </Card>
    );
}

const ANALYSES = {
    history: { file: 'history', periods: ['24h', '7d', '30d', '90d'] },
    shifts: { file: 'by-shift', periods: ['7d', '30d', '90d'] },
    losses: { file: 'losses', periods: ['24h', '7d', '30d', '90d'] },
} satisfies Record<string, { file: 'history' | 'by-shift' | 'losses'; periods: OEEPeriodName[] }>;

/** What a line did over a period, and the file of it. The losses are of one line at a time. */
function Analysis({ of, profiles, loading }: { of: keyof typeof ANALYSES; profiles: OEEProfile[]; loading: boolean }) {
    const { t, i18n } = useTranslation();
    const [picked, setPicked] = useState<number | null>(null);
    const [period, setPeriod] = useState<OEEPeriodName>('7d');
    const { file, periods } = ANALYSES[of];
    const { from, bucket } = OEE_PERIODS[period];
    const line = profiles.some((p) => p.id === picked) ? picked : of === 'losses' ? profiles[0]?.id ?? null : null;
    // All the lines together have a target when it is the same for each.
    const targets = new Set(profiles.filter((p) => (line === null ? p.enabled : p.id === line)).map((p) => p.target_oee));
    const target = targets.size === 1 ? [...targets][0] : undefined;
    if (loading) return <PageSkeleton variant="table" rows={5} />;
    if (profiles.length === 0) {
        return (
            <Card>
                <CardHeader><CardTitle className="sr-only">{t(`oeeProfiles.tab_${of}`)}</CardTitle></CardHeader>
                <CardContent><EmptyState icon={Gauge} title={t('oeeProfiles.empty')} description={t('oeeProfiles.analysis_empty')} /></CardContent>
            </Card>
        );
    }
    return (
        <div className="space-y-4">
            <AnalysisBar profiles={profiles} line={line} onLine={setPicked} all={of !== 'losses'} period={period} onPeriod={setPeriod} periods={periods}
                onExport={() => oeeApi.exportCSV(file, { profile_id: line ?? undefined, from, lang: i18n.language, ...(of === 'history' && { bucket }) })} />
            {of === 'history' && <OEEHistoryChart line={line} period={period} target={target} />}
            {of === 'shifts' && <OEEShiftMatrix line={line} period={period} target={target} />}
            {of === 'losses' && line !== null && <OEELossPareto line={line} period={period} />}
        </div>
    );
}

export default OEEProfilesPage;
