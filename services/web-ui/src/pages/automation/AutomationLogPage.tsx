import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ScrollText } from '@/components/icons';

import { automationApi, type Run } from '@/api/automation';
import { PickOrg } from '@/components/buildings/common';
import { RunsTable } from '@/components/automation/common';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { Segmented, Toolbar } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { usePagination } from '@/hooks/useDataTable';
import { livePoll } from '@/lib/livePoll';
import { useNavigationStore } from '@/stores/useNavigationStore';

const NONE: Run[] = [];

// The execution log of schedules and scenes (docs/modules/AUTOMATION.md): what
// was written, to what, with what result, who or what triggered it.
export default function AutomationLogPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [kind, setKind] = useState<'all' | 'schedule' | 'scene'>('all');
    const runs = useQuery({
        queryKey: ['automation-runs', 'all', kind, selectedOrgId],
        queryFn: () => automationApi.runs({ kind: kind === 'all' ? undefined : kind, limit: 300 }),
        enabled: !!selectedOrgId,
        refetchInterval: livePoll(15_000),
    });
    const pager = usePagination(runs.data ?? NONE, 50);
    if (!selectedOrgId) return <PickOrg title={t('auto.log_title')} />;
    return (
        <div className="space-y-4">
            <PageHeader title={t('auto.log_title')} description={t('auto.log_hint')}
                breadcrumbs={[{ label: t('auto.schedules_title'), to: '/automation' }, { label: t('auto.log_title') }]} />
            <Toolbar>
                <Segmented label={t('auto.log_what')} value={kind} onValueChange={setKind} options={[
                    { value: 'all', label: t('auto.kind_all') }, { value: 'schedule', label: t('auto.schedules_title') }, { value: 'scene', label: t('auto.scenes_title') },
                ]} />
            </Toolbar>
            <QueryState isLoading={runs.isLoading} error={runs.data ? null : runs.error} onRetry={() => void runs.refetch()}>
                <div className="overflow-hidden rounded-lg border bg-card">
                    {(runs.data ?? NONE).length === 0
                        ? <EmptyState icon={ScrollText} title={t('auto.log_none')} description={t('auto.log_none_hint')} />
                        : <RunsTable runs={pager.visible} showRef />}
                </div>
                <DataTablePagination {...pager} />
            </QueryState>
        </div>
    );
}
