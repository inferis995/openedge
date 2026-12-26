import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEEProfile } from '@/api/dashboard';
import { Download, Gauge, Pencil, Plus, Power, PowerOff, RotateCw, Trash2 } from '@/components/icons';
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
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { MoreActions } from '@/components/ui/more-actions';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { InfoTip } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { formatNumber, formatPercent, MISSING, OEE_PERIODS, windowHours, type OEEPeriodName } from '@/lib/oee';
import { recomputeSteps, switched } from '@/lib/oeeProfile';
import { cn } from '@/lib/utils';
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
    // While the lines load the menu has its place: the buttons beside it do not move.
    const hasMenu = profiles.isPending || list.length > 0;
    const exportLines = () => {
        void oeeApi.exportCSV('profiles', { lang: i18n.language }).catch((e: unknown) => showApiError(e, t('oeeProfiles.export_failed')));
    };
    const subtitle = t('oeeProfiles.subtitle');
    const lastWord = subtitle.lastIndexOf(' ') + 1; // the info button never goes to a new line alone
    return (
        <div className="space-y-5">
            <SettingsPageHeader
                title={t('oeeProfiles.title')}
                description={<>
                    {subtitle.slice(0, lastWord)}
                    <span className="whitespace-nowrap">
                        {subtitle.slice(lastWord)}
                        <InfoTip label={t('vx.oee.how')} className="ml-1 align-middle">{t('vx.oee_formula')}</InfoTip>
                    </span>
                </>}
                secondaryActions={<>
                    <Button asChild variant="outline">
                        <Link to="/tv/oee" target="_blank" title={t('oeeProfiles.tv_mode_hint')}>{t('oeeProfiles.tv_mode')}</Link>
                    </Button>
                    <MoreActions actions={[
                        hasMenu && { id: 'export', label: t('oeeProfiles.export_lines'), icon: Download, disabled: profiles.isPending, onSelect: exportLines },
                        isAdmin && hasMenu && { id: 'recompute', label: t('oeeProfiles.recompute'), icon: RotateCw, disabled: profiles.isPending || recompute.isPending, onSelect: recompute.ask },
                    ]} />
                </>}
                actions={isAdmin && <Button onClick={() => setEditing(null)}><Plus size={16} /> {t('oeeProfiles.new_profile')}</Button>}
            />

            <Tabs value={tab} onValueChange={(v) => setParams(v === 'profiles' ? {} : { tab: v }, { replace: true })}>
                <TabsList>
                    {TABS.map((x) => <TabsTrigger key={x} value={x}>{t(`oeeProfiles.tab_${x}`)}</TabsTrigger>)}
                </TabsList>
                <TabsContent value="profiles">
                    {profiles.isPending ? <PageSkeleton variant="table" rows={3} />
                        : profiles.isError && !profiles.data ? <ErrorState title={t('oeeProfiles.load_error')} error={profiles.error} onRetry={() => void profiles.refetch()} />
                            : <Profiles list={list} edit={isAdmin ? setEditing : undefined} />}
                </TabsContent>
                {(['history', 'shifts', 'losses'] as const).map((x) => (
                    <TabsContent key={x} value={x}><Analysis of={x} profiles={list} loading={profiles.isPending} /></TabsContent>
                ))}
                <TabsContent value="alerts"><OEEAlertRules profiles={list} /></TabsContent>
                <TabsContent value="sites"><OEEHierarchyView /></TabsContent>
            </Tabs>

            {editing !== undefined && <ProfileEditor profile={editing} onClose={() => setEditing(undefined)} />}
        </div>
    );
};

const RECOMPUTED_DAYS = 90;

/** Works the last months of the history out again, as after a change of a line, of the shifts or of the maintenance. */
function useRecompute() {
    const { t } = useTranslation();
    const queries = useQueryClient();
    const { mutate, isPending } = useMutation({
        mutationFn: async () => {
            for (const period of recomputeSteps(RECOMPUTED_DAYS)) await oeeApi.recompute(period);
        },
        onSuccess: () => showApiSuccess(t('oeeProfiles.recomputed', { days: RECOMPUTED_DAYS })),
        onError: (e) => showApiError(e, t('oeeProfiles.recompute_failed')),
        // Also after an error: the days worked out before it are new.
        onSettled: () => {
            for (const key of ['oee-history', 'oee-history-v2', 'oee-by-shift']) void queries.invalidateQueries({ queryKey: [key] });
        },
    });
    const ask = async () => {
        if (await confirmAction({ title: t('oeeProfiles.recompute_ask', { days: RECOMPUTED_DAYS }), description: t('oeeProfiles.recompute_desc'), confirmLabel: t('oeeProfiles.recompute') })) mutate();
    };
    return { isPending, ask: () => void ask() };
}

// Beside the menu of the settings there is not always room for eight columns:
// what would be out of sight is then written under the name.
const WIDE = 'sm:hidden @3xl:table-cell';
const NARROW = 'hidden sm:block @3xl:hidden';

function Profiles({ list, edit }: { list: OEEProfile[]; edit?: (p: OEEProfile | null) => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const queries = useQueryClient();
    const changed = () => {
        for (const key of ['oee-profiles', 'oee-hierarchy', 'dashboard-overview']) void queries.invalidateQueries({ queryKey: [key] });
    };
    const remove = async (p: OEEProfile) => {
        if (!(await confirmAction({ title: t('ask.delete_named', { name: p.name }), description: t('oeeProfiles.delete_desc'), destructive: true }))) return;
        try {
            await oeeApi.deleteProfile(p.id);
            showApiSuccess(t('oeeProfiles.deleted'));
        } catch (e) {
            showApiError(e, t('oeeProfiles.delete_failed'));
        }
        changed();
    };
    const toggle = async (p: OEEProfile) => {
        try {
            await oeeApi.updateProfile(p.id, switched(p));
        } catch (e) {
            showApiError(e, t('oeeProfiles.save_failed'));
        }
        changed();
    };
    // What each factor is measured with; what has no tag is estimated or left out.
    const measured = (p: OEEProfile) => [
        t(p.run_time_tag_id ? 'oeeProfiles.by_run_tag' : p.availability_mode === 'alarms' ? 'oeeProfiles.by_alarms_short' : 'oeeProfiles.by_values_short'),
        p.produced_tag_id && p.target_pieces_per_hour > 0 && t('oeeProfiles.by_pieces'),
        p.produced_tag_id && p.good_tag_id && t('oeeProfiles.by_good'),
    ].filter(Boolean).join(', ');
    const hours = (p: OEEProfile) => t('oeeProfiles.last_hours', windowHours(p.window_minutes, lang));
    const rate = (p: OEEProfile) => (p.target_pieces_per_hour > 0 ? formatNumber(p.target_pieces_per_hour, Number.isInteger(p.target_pieces_per_hour) ? 0 : 1, lang) : null);
    if (list.length === 0) {
        return (
            <Card>
                <EmptyState icon={Gauge} title={t('oeeProfiles.empty')} description={t('oeeProfiles.empty_hint')}
                    action={edit && <Button variant="outline" onClick={() => edit(null)}><Plus size={16} /> {t('oeeProfiles.new_profile')}</Button>} />
            </Card>
        );
    }
    const none = <span className="text-muted-foreground">{MISSING}</span>;
    return (
        <Card className="@container overflow-hidden">
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('oee.line')}</TableHead>
                        <TableHead className={WIDE}>{t('oeeProfiles.area')}</TableHead>
                        <TableHead className={WIDE}>{t('oeeProfiles.measured_with')}</TableHead>
                        <TableHead className={WIDE}>{t('oeeProfiles.col_window')}</TableHead>
                        <TableHead className={cn('text-right', WIDE)}>{t('oeeProfiles.col_rate')}</TableHead>
                        <TableHead className="text-right">{t('oeeProfiles.target')}</TableHead>
                        <TableHead>{t('oeeProfiles.status')}</TableHead>
                        {edit && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {list.map((p) => (
                        <TableRow key={p.id} className={cn(!p.enabled && 'text-muted-foreground')}>
                            <TableCell>
                                <div className="min-w-0">
                                    <p className="font-medium">{p.name}</p>
                                    {p.description && <p className="text-xs text-muted-foreground">{p.description}</p>}
                                    <div className={cn('text-xs text-muted-foreground', NARROW)}>
                                        {p.area_name && <p>{p.area_name}</p>}
                                        <p>{measured(p)}</p>
                                        <p>{[hours(p), rate(p) && `${rate(p)} ${t('oeeProfiles.pph_unit')}`].filter(Boolean).join(', ')}</p>
                                    </div>
                                </div>
                            </TableCell>
                            <TableCell className={WIDE}>{p.area_name || none}</TableCell>
                            <TableCell className={WIDE}>{measured(p)}</TableCell>
                            <TableCell className={cn('whitespace-nowrap', WIDE)}>{hours(p)}</TableCell>
                            <TableCell className={cn('whitespace-nowrap text-right', WIDE)}>
                                {rate(p) ? <span>{rate(p)} <span className="text-muted-foreground">{t('oeeProfiles.pph_unit')}</span></span> : none}
                            </TableCell>
                            <TableCell className="whitespace-nowrap text-right">{formatPercent(p.target_oee, Number.isInteger(p.target_oee) ? 0 : 1, lang)}</TableCell>
                            <TableCell><StatusBadge tone={p.enabled ? 'good' : 'neutral'}>{t(p.enabled ? 'oeeProfiles.on' : 'oeeProfiles.off')}</StatusBadge></TableCell>
                            {edit && (
                                <TableCell>
                                    <RowActions label={p.name} actions={[
                                        { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: () => edit(p) },
                                        { id: 'toggle', label: t(p.enabled ? 'oee.disable' : 'oee.enable'), icon: p.enabled ? PowerOff : Power, onSelect: () => void toggle(p) },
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
    history: { file: 'history', periods: ['24h', '7d', '30d', '90d'], help: 'oee.history_help' },
    shifts: { file: 'by-shift', periods: ['7d', '30d', '90d'], help: 'oee.shifts_help' },
    losses: { file: 'losses', periods: ['24h', '7d', '30d', '90d'], help: 'oee.losses_from' },
} satisfies Record<string, { file: 'history' | 'by-shift' | 'losses'; periods: OEEPeriodName[]; help: string }>;

/** What a line did over a period, and the file of it. The losses are of one line at a time. */
function Analysis({ of, profiles, loading }: { of: keyof typeof ANALYSES; profiles: OEEProfile[]; loading: boolean }) {
    const { t, i18n } = useTranslation();
    const [picked, setPicked] = useState<number | null>(null);
    const [period, setPeriod] = useState<OEEPeriodName>('7d');
    const { file, periods, help } = ANALYSES[of];
    const { from, bucket } = OEE_PERIODS[period];
    const line = profiles.some((p) => p.id === picked) ? picked : of === 'losses' ? profiles[0]?.id ?? null : null;
    // All the lines together have a target when it is the same for each.
    const targets = new Set(profiles.filter((p) => (line === null ? p.enabled : p.id === line)).map((p) => p.target_oee));
    const target = targets.size === 1 ? [...targets][0] : undefined;
    if (loading) return <PageSkeleton variant="table" rows={5} />;
    if (profiles.length === 0) {
        return (
            <Card><EmptyState icon={Gauge} title={t('oeeProfiles.empty')} description={t('oeeProfiles.analysis_empty')} /></Card>
        );
    }
    return (
        <div className="space-y-4">
            <AnalysisBar profiles={profiles} line={line} onLine={setPicked} all={of !== 'losses'} period={period} onPeriod={setPeriod} periods={periods} help={t(help)}
                onExport={() => oeeApi.exportCSV(file, { profile_id: line ?? undefined, from, lang: i18n.language, ...(of === 'history' && { bucket }) })} />
            {of === 'history' && <OEEHistoryChart line={line} period={period} target={target} />}
            {of === 'shifts' && <OEEShiftMatrix line={line} period={period} target={target} />}
            {of === 'losses' && line !== null && <OEELossPareto line={line} period={period} />}
        </div>
    );
}

export default OEEProfilesPage;
