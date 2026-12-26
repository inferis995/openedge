import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { protocolServersApi, type ClientCertificate } from '@/api/protocolServers';
import { CopyField } from '@/components/settings/CopyField';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { saveBlob } from '@/lib/download';
import { fmtWhen } from '@/lib/mesFormat';
import type { StatusTone } from '@/lib/status';

const KEY = ['protocol-servers', 'certificates'];
const TONE: Record<ClientCertificate['status'], StatusTone> = { trusted: 'good', rejected: 'critical', pending: 'warning' };

export function CertificatesTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const q = useQuery({ queryKey: KEY, queryFn: protocolServersApi.certificates });
    const d = q.data;
    const act = async (fn: () => Promise<void>) => {
        try {
            await fn();
            await qc.invalidateQueries({ queryKey: KEY });
        } catch (e) {
            showApiError(e);
        }
    };
    const reset = async () => {
        if (await confirmAction({ title: t('protocolServers.certs.reset_confirm'), description: t('protocolServers.certs.reset_desc'), confirmLabel: t('protocolServers.certs.reset'), destructive: true })) {
            await act(protocolServersApi.resetServerCertificate);
        }
    };
    const clients = d?.clients ?? [];
    return (
        <QueryState isLoading={q.isLoading} error={d ? undefined : q.error} onRetry={() => void q.refetch()}>
            <div className="space-y-6">
                <SettingsCard title={t('protocolServers.certs.server')} description={t('protocolServers.certs.server_desc')}
                    footer={d?.server_certificate ? (
                        <div className="flex flex-wrap gap-2">
                            <Button variant="outline" onClick={() => saveBlob(new Blob([d.server_certificate], { type: 'application/x-pem-file' }), 'openedge-opcua-server.pem')}>{t('protocolServers.certs.download')}</Button>
                            <Button variant="outline" onClick={() => void reset()}>{t('protocolServers.certs.reset')}</Button>
                        </div>
                    ) : undefined}>
                    {d?.server_thumbprint ? (
                        <Field label={t('protocolServers.certs.thumbprint')} htmlFor="ps-thumb">
                            <CopyField id="ps-thumb" value={d.server_thumbprint} label={t('protocolServers.certs.thumbprint')} />
                        </Field>
                    ) : <p className="text-sm text-muted-foreground">{t('protocolServers.certs.none_yet')}</p>}
                </SettingsCard>
                <Section title={t('protocolServers.certs.clients')} description={t('protocolServers.certs.clients_hint')}>
                    <div className="overflow-hidden rounded-lg border bg-card">
                        {clients.length === 0 ? <p className="p-6 text-center text-sm text-muted-foreground">{t('protocolServers.certs.no_clients')}</p> : (
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('protocolServers.certs.client')}</TableHead>
                                        <TableHead>{t('protocolServers.certs.state')}</TableHead>
                                        <TableHead>{t('protocolServers.status.last_seen')}</TableHead>
                                        <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {clients.map((c) => (
                                        <TableRow key={c.thumbprint}>
                                            <TableCell className="align-top">
                                                <div className="min-w-0">
                                                    <p className="break-words font-medium">{c.subject || '–'}</p>
                                                    <p className="break-all font-mono text-xs text-muted-foreground">{c.thumbprint}</p>
                                                </div>
                                            </TableCell>
                                            <TableCell className="align-top"><StatusBadge tone={TONE[c.status]}>{t(`protocolServers.certs.status.${c.status}`)}</StatusBadge></TableCell>
                                            <TableCell className="align-top whitespace-nowrap">{fmtWhen(c.last_seen)}</TableCell>
                                            <TableCell className="align-top">
                                                <RowActions label={c.subject || c.thumbprint} actions={[
                                                    ...(c.status !== 'trusted' ? [{ id: 'trust', label: t('protocolServers.certs.trust'), primary: c.status === 'pending', onSelect: () => void act(() => protocolServersApi.decideCertificate(c.thumbprint, 'trusted')) }] : []),
                                                    ...(c.status !== 'rejected' ? [{ id: 'reject', label: t('protocolServers.certs.reject'), onSelect: () => void act(() => protocolServersApi.decideCertificate(c.thumbprint, 'rejected')) }] : []),
                                                    { id: 'forget', label: t('protocolServers.certs.forget'), destructive: true, separatorBefore: true, onSelect: () => void act(() => protocolServersApi.forgetCertificate(c.thumbprint)) },
                                                ]} />
                                            </TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        )}
                    </div>
                </Section>
            </div>
        </QueryState>
    );
}
