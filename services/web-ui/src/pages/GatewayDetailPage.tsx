import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { gatewaysApi } from '@/api/gateways';
import { CopyGatewayDialog } from '@/components/gateways/CopyGatewayDialog';
import { DiagnosticsView } from '@/components/gateways/DiagnosticsView';
import { GatewayFormDialog } from '@/components/gateways/GatewayFormDialog';
import { Button } from '@/components/ui/button';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { ConnectionBanner } from '@/components/verticals/kit';
import { driverLabel, formatScanRate, gatewayConnection, gatewayName, isPolled } from '@/lib/gatewayDrivers';
import { GATEWAY_TONE, gatewayState } from '@/lib/gatewayStatus';
import { useAuthStore } from '@/stores/useAuthStore';

/** One gateway: whether its device answers, how the readings go, which tags are not good and why. It follows the driver while it is open. */
export default function GatewayDetailPage() {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const id = Number(useParams().id);
    const [dialog, setDialog] = useState<'edit' | 'copy' | null>(null);
    const { data: gateway } = useQuery({ queryKey: ['gateway', id], queryFn: () => gatewaysApi.get(id), enabled: id > 0 });
    const { data, error, isLoading, refetch, dataUpdatedAt } = useQuery({
        queryKey: ['gateway-diagnostics', id],
        queryFn: () => gatewaysApi.diagnostics(id),
        enabled: id > 0,
        refetchInterval: 5_000,
    });
    const crumbs = [{ label: t('nav.gateways'), to: '/gateways' }];

    if (isLoading) return <PageSkeleton variant="form" rows={4} />;
    if (!data) {
        return (
            <div className="space-y-6">
                <PageHeader breadcrumbs={crumbs} title={t('gatewayDiagnostics.title')} />
                <ErrorState title={t('gatewayDiagnostics.load_error')} error={error} onRetry={() => void refetch()} />
            </div>
        );
    }

    const state = gatewayState({ ...data, state: data.driver?.state });
    const where = gateway && gatewayConnection(gateway);
    const about = [
        driverLabel(data.driver_type), where?.address, where?.detail,
        gateway && isPolled(gateway.driver_type) && t('gatewaysPage.cfg_scan', { time: formatScanRate(gateway.scan_rate_ms) }),
    ].filter(Boolean).join(', ');
    return (
        <div className="space-y-6">
            <PageHeader breadcrumbs={crumbs} title={<span className="break-words">{gatewayName(data)}</span>} description={<span className="break-words">{about}</span>}
                actions={
                    <>
                        {isAdmin() && gateway && (
                            <>
                                <Button variant="outline" onClick={() => setDialog('copy')}>{t('gatewaysPage.copy')}</Button>
                                <Button variant="outline" onClick={() => setDialog('edit')}>{t('common.edit')}</Button>
                            </>
                        )}
                        <Button variant="outline" asChild><Link to={`/tags?gateway_id=${id}`}>{t('coreTables.gw.open_tags')}</Link></Button>
                    </>
                }>
                <p className="pt-1"><StatusBadge tone={GATEWAY_TONE[state]}>{t(`coreTables.gw.status_${state}`)}</StatusBadge></p>
            </PageHeader>
            <ConnectionBanner errors={error ? [error] : []} lastUpdate={dataUpdatedAt || undefined} />
            <DiagnosticsView data={data} />
            {gateway && dialog === 'edit' && <GatewayFormDialog editing={gateway} onClose={() => setDialog(null)} />}
            {gateway && dialog === 'copy' && <CopyGatewayDialog gateway={gateway} onClose={() => setDialog(null)} />}
        </div>
    );
}
