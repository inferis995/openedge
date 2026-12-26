import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router-dom';
import { historyApi } from '@/api/history';
import { ConnectionsTab } from '@/components/history/ConnectionsTab';
import { ReadingsTab } from '@/components/history/ReadingsTab';
import { UsersTab } from '@/components/history/UsersTab';
import { RotateCw } from '@/components/icons';
import { PeriodPicker } from '@/components/trend/PeriodPicker';
import { Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { PageHeader } from '@/components/ui/page-header';
import { PageSkeleton } from '@/components/ui/page-state';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { useKnownPlantZone } from '@/hooks/usePlantZone';
import { browserZone, periodWords, zoneDiffers } from '@/lib/historyFormat';
import { decodeHistory, encodeHistory, HISTORY_TABS, rememberedHistory, rememberHistory, type HistoryTab, type HistoryView } from '@/lib/historyView';
import { followsNow, resolvePeriod } from '@/lib/trendPeriod';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** What was stored, as numbers: the readings of some tags, when gateways came and went, what users did. */
export default function HistoryPage() {
    const { t } = useTranslation();
    const tz = useKnownPlantZone();
    return (
        <div className="space-y-6">
            <PageHeader title={t('historyPage.title')} description={t('historyPage.subtitle')} />
            {tz ? <History tz={tz} /> : <PageSkeleton rows={8} />}
        </div>
    );
}

function History({ tz }: { tz: string }) {
    const { t, i18n } = useTranslation();
    const client = useQueryClient();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const seesUsers = useAuthStore((s) => s.user?.role === 'admin' || s.user?.permissions?.can_view_audit === true);
    const [address, setAddress] = useSearchParams();
    // A table one is reading does not move under the eyes: now is when it was asked for.
    const [now, setNow] = useState(() => Date.now());

    const view = useMemo(() => decodeHistory(address, orgId === null ? null : rememberedHistory(orgId), now), [address, orgId, now]);
    const tabs = HISTORY_TABS.filter((x) => x !== 'users' || seesUsers);
    const tab = tabs.includes(view.tab) ? view.tab : 'readings';
    const span = useMemo(() => resolvePeriod(view.period, now, tz), [view.period, now, tz]);

    const change = (part: Partial<HistoryView>) => {
        const next = { ...view, ...part };
        if (orgId !== null) rememberHistory(orgId, next);
        setAddress(encodeHistory(next), { replace: true });
    };
    const refresh = () => {
        if (followsNow(view.period)) setNow(Date.now());
        else void client.invalidateQueries({ queryKey: ['history'] });
    };
    const since = useQuery({
        queryKey: ['history', 'range', view.tags],
        queryFn: ({ signal }) => historyApi.range(view.tags, signal),
        enabled: tab === 'readings' && view.tags.length > 0, staleTime: 5 * 60_000, retry: false,
    });

    return (
        <>
            <div className="space-y-2">
                <Toolbar>
                    <PeriodPicker value={view.period} tz={tz} since={since.data?.first} onChange={(period) => { setNow(Date.now()); change({ period }); }} />
                    <IconButton icon={RotateCw} label={t('historyPage.refresh')} variant="outline" onClick={refresh} />
                    <span className="text-sm text-muted-foreground first-letter:capitalize">{'preset' in view.period && periodWords(span, tz, i18n.language, t)}</span>
                </Toolbar>
                {tab !== 'readings' && zoneDiffers(tz, span.to) && <p className="text-xs text-muted-foreground">{t('historyTools.period.zone', { zone: tz, mine: browserZone() })}</p>}
            </div>
            <Tabs value={tab} onValueChange={(v) => change({ tab: v as HistoryTab })}>
                <TabsList>
                    {tabs.map((x) => <TabsTrigger key={x} value={x}>{t(`historyPage.tab_${x}`)}</TabsTrigger>)}
                </TabsList>
                <TabsContent value="readings"><ReadingsTab ids={view.tags} onIds={(tags) => change({ tags })} period={view.period} span={span} tz={tz} /></TabsContent>
                <TabsContent value="connections"><ConnectionsTab span={span} now={followsNow(view.period)} tz={tz} /></TabsContent>
                {seesUsers && <TabsContent value="users"><UsersTab span={span} tz={tz} /></TabsContent>}
            </Tabs>
        </>
    );
}
