import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { AlertTriangle, Eye, KeyRound, RefreshCw } from '@/components/icons';
import { mqttMaintenanceApi } from '@/api/mqttClients';
import { organizationsApi } from '@/api/organizations';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { IconButton } from '@/components/ui/icon-button';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';

/**
 * Global-admin maintenance over every organization's external MQTT logins,
 * plus the read-only reconciliation of what the broker actually knows.
 * Creation stays with the organization (Settings, MQTT logins): this panel
 * governs what exists, whether it is enabled, whether the broker still knows
 * it.
 */
export default function MqttMaintenancePanel() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [orgFilter, setOrgFilter] = useState<string>('all');
    const [showBroker, setShowBroker] = useState(false);
    // Held only while its dialog is open.
    const [revealed, setRevealed] = useState<{ username: string; password: string } | null>(null);
    const [revealing, setRevealing] = useState(false);

    const { data: orgs = [] } = useQuery({
        queryKey: ['organizations'],
        queryFn: () => organizationsApi.getAll(),
    });

    const registry = useQuery({
        queryKey: ['mqtt-maintenance', orgFilter],
        queryFn: () =>
            mqttMaintenanceApi.listAll(orgFilter === 'all' ? undefined : Number(orgFilter)),
    });

    const broker = useQuery({
        queryKey: ['mqtt-broker-clients'],
        queryFn: () => mqttMaintenanceApi.brokerClients(),
        enabled: showBroker,
        staleTime: 30_000,
    });

    // Always the whole registry: compared with one organization's logins, everybody else's would look unknown.
    const all = useQuery({
        queryKey: ['mqtt-maintenance', 'all'],
        queryFn: () => mqttMaintenanceApi.listAll(undefined),
        enabled: showBroker,
    });

    const refresh = () => {
        void qc.invalidateQueries({ queryKey: ['mqtt-maintenance'] });
        void qc.invalidateQueries({ queryKey: ['mqtt-broker-clients'] });
    };

    const reveal = async (id: number) => {
        setRevealing(true);
        try {
            const r = await mqttMaintenanceApi.revealPassword(id);
            setRevealed({ username: r.username, password: r.password });
        } catch (e) {
            showApiError(e);
        } finally {
            setRevealing(false);
        }
    };

    const logins = registry.data?.items ?? [];
    const known = new Set((all.data?.items ?? []).map((c) => c.username));
    const identities = broker.data?.items ?? [];
    /** Whose an identity is; null when nothing here explains it (made by hand, or left by a deleted organization). */
    const owner = (b: { username: string; roles: string[] }): string | null => {
        if (b.roles.includes('openedge-platform')) return 'OpenEdge';
        if (known.has(b.username)) return t('mqttMaintenance.owner_login');
        const m = /^org-(\d+)(-ui)?$/.exec(b.username);
        const org = m && orgs.find((o) => o.id === Number(m[1]));
        if (!m || !org) return null;
        return t(m[2] ? 'mqttMaintenance.owner_ui' : 'mqttMaintenance.owner_drivers', { org: org.name });
    };
    const orphaned = all.data && orgs.length > 0 ? identities.filter((b) => owner(b) === null) : [];

    return (
        <>
            <Section title={t('mqttMaintenance.registry_title')}
                description={<>{t('mqttMaintenance.registry_desc')} <Link to="/settings/security/mqtt" className="font-medium text-primary hover:underline">{t('settings.item.mqtt_logins')}</Link></>}
                actions={
                    <>
                        <NativeSelect value={orgFilter} onChange={(e) => setOrgFilter(e.target.value)} aria-label={t('mqttMaintenance.org')}>
                            <option value="all">{t('mqttMaintenance.all_orgs')}</option>
                            {orgs.map((o) => <option key={o.id} value={String(o.id)}>{o.name}</option>)}
                        </NativeSelect>
                        <IconButton icon={RefreshCw} label={t('common.refresh')} variant="outline" onClick={refresh} spin={registry.isFetching} />
                    </>
                }>
                <QueryState isLoading={registry.isLoading} error={registry.data ? undefined : registry.error} onRetry={() => void registry.refetch()}>
                    <div className="overflow-hidden rounded-lg border bg-card">
                        {logins.length === 0 ? (
                            <EmptyState icon={KeyRound} title={t('mqttMaintenance.empty_title')} description={t('mqttMaintenance.empty_desc')} />
                        ) : (
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('mqttClients.what_for')}</TableHead>
                                        <TableHead>{t('mqttMaintenance.org')}</TableHead>
                                        <TableHead>{t('mqttClients.username')}</TableHead>
                                        <TableHead>{t('mqttClients.status')}</TableHead>
                                        <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {logins.map((c) => (
                                        <TableRow key={c.id}>
                                            <TableCell className="font-medium">{c.description}</TableCell>
                                            <TableCell>{c.org_name}</TableCell>
                                            <TableCell className="break-all font-mono text-xs">{c.username}</TableCell>
                                            <TableCell>
                                                <StatusBadge tone={!c.on_broker ? 'critical' : c.enabled ? 'good' : 'neutral'}>
                                                    {!c.on_broker ? t('mqttClients.stale') : c.enabled ? t('mqttClients.active') : t('mqttClients.disabled')}
                                                </StatusBadge>
                                            </TableCell>
                                            <TableCell className="text-right">
                                                <Button variant="outline" size="sm" disabled={revealing} onClick={() => void reveal(c.id)}>
                                                    <Eye className="size-4" />{t('mqttClients.show')}
                                                </Button>
                                            </TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        )}
                    </div>
                </QueryState>
            </Section>

            <Section title={t('mqttMaintenance.broker_title')} description={t('mqttMaintenance.broker_desc')}
                actions={<Button variant="outline" size="sm" aria-expanded={showBroker} onClick={() => setShowBroker((v) => !v)}>{showBroker ? t('common.hide') : t('common.show')}</Button>}>
                {showBroker && (
                    <QueryState isLoading={broker.isLoading || all.isLoading} error={broker.data ? undefined : broker.error} onRetry={() => void broker.refetch()}>
                        <div className="space-y-3">
                            {orphaned.length > 0 && (
                                <Alert variant="warning">
                                    <AlertTriangle aria-hidden />
                                    <AlertTitle>{t('mqttMaintenance.orphans_title', { count: orphaned.length })}</AlertTitle>
                                    <AlertDescription className="text-muted-foreground">{t('mqttMaintenance.orphans_desc')}</AlertDescription>
                                </Alert>
                            )}
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('mqttClients.username')}</TableHead>
                                            <TableHead>{t('mqttMaintenance.roles')}</TableHead>
                                            <TableHead>{t('mqttMaintenance.owner')}</TableHead>
                                            <TableHead>{t('mqttClients.status')}</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {[...identities].sort((a, b) => Number(orphaned.includes(b)) - Number(orphaned.includes(a))).map((b) => (
                                            <TableRow key={b.username}>
                                                <TableCell className="break-all font-mono text-xs">{b.username}</TableCell>
                                                <TableCell className="break-all font-mono text-xs">{b.roles.join(', ') || <span className="text-muted-foreground">–</span>}</TableCell>
                                                <TableCell>{orphaned.includes(b) ? <StatusBadge tone="warning">{t('mqttMaintenance.owner_unknown')}</StatusBadge> : owner(b)}</TableCell>
                                                <TableCell><StatusBadge tone={b.disabled ? 'neutral' : 'good'}>{b.disabled ? t('mqttClients.disabled') : t('mqttClients.active')}</StatusBadge></TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                        </div>
                    </QueryState>
                )}
            </Section>

            <Dialog open={!!revealed} onOpenChange={(open) => { if (!open) setRevealed(null); }}>
                <DialogContent className="max-w-md">
                    <DialogHeader>
                        <DialogTitle>{t('mqttMaintenance.password_title')}</DialogTitle>
                        <DialogDescription>{t('mqttClients.show_desc')}</DialogDescription>
                    </DialogHeader>
                    <DetailList>
                        <DetailItem label={t('mqttClients.username')}><code className="select-all break-all font-mono">{revealed?.username}</code></DetailItem>
                        <DetailItem label={t('mqttClients.password')}><code className="select-all break-all font-mono">{revealed?.password}</code></DetailItem>
                    </DetailList>
                    <DialogFooter>
                        <Button onClick={() => setRevealed(null)}>{t('mqttClients.saved_it')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    );
}
