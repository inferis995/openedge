import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ScrollText } from '@/components/icons';

import { automationApi } from '@/api/automation';
import { Card, CardContent } from '@/components/ui/card';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { RunsTable } from '@/components/automation/common';
import { useNavigationStore } from '@/stores/useNavigationStore';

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
        refetchInterval: 15_000,
    });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('auto.pick_org')}</p>;
    return (
        <div className="space-y-4">
            <PageHeader title={t('auto.log_title')} icon={ScrollText} description={t('auto.log_hint')}
                breadcrumbs={[{ label: t('auto.schedules_title'), to: '/automation' }, { label: t('auto.log_title') }]}
                actions={
                    <Select value={kind} onValueChange={(v) => setKind(v as typeof kind)}>
                        <SelectTrigger className="w-44"><SelectValue /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="all">{t('auto.kind_all')}</SelectItem>
                            <SelectItem value="schedule">{t('auto.kind_schedule')}</SelectItem>
                            <SelectItem value="scene">{t('auto.kind_scene')}</SelectItem>
                        </SelectContent>
                    </Select>
                } />
            <QueryState isLoading={runs.isLoading} error={runs.error} onRetry={() => void runs.refetch()}>
                <Card><CardContent className="pt-4"><RunsTable runs={runs.data ?? []} showRef /></CardContent></Card>
            </QueryState>
        </div>
    );
}
