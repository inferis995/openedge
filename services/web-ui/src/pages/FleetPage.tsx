import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { RefreshCw, RotateCcw, Server, Upload } from '@/components/icons';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import i18n from '@/i18n';
import { when } from '@/lib/backup';
import { confirmAction } from '@/lib/confirm';
import { startLoad } from '@/lib/startLoad';
import { useAuthStore } from '@/stores/useAuthStore';

interface EdgeStatus {
    org_id: number;
    org_name: string;
    online: boolean;
    last_ping: string | null;
    gateway_count: number;
}

const fleetApi = {
    async getStatus(): Promise<EdgeStatus[]> {
        const token = useAuthStore.getState().token;
        const r = await fetch('/api/fleet/status', {
            headers: { Authorization: `Bearer ${token}` },
        });
        if (!r.ok) throw new Error('Failed to fetch fleet status');
        return (await r.json()) ?? [];
    },
    async restartEdge(orgId: number): Promise<void> {
        const token = useAuthStore.getState().token;
        const r = await fetch(`/api/organizations/${orgId}/edge-restart`, {
            method: 'POST',
            headers: { Authorization: `Bearer ${token}` },
        });
        if (!r.ok) throw new Error('Failed to restart edge');
    },
    async updateEdge(orgId: number, version: string, image: string): Promise<void> {
        const token = useAuthStore.getState().token;
        const r = await fetch(`/api/organizations/${orgId}/edge-update`, {
            method: 'POST',
            headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
            body: JSON.stringify({ version, image }),
        });
        if (!r.ok) throw new Error('Failed to send OTA update');
    },
};

/** A box that never called is not a fault: most organizations on one server have none. */
const stateOf = (o: EdgeStatus) => (o.online ? 'online' : o.last_ping ? 'offline' : 'never');

const FleetPage = () => {
    const { t } = useTranslation();
    const [fleet, setFleet] = useState<EdgeStatus[] | null>(null);
    const [failed, setFailed] = useState(false);
    const [loading, setLoading] = useState(true);
    const [actionOrgId, setActionOrgId] = useState<number | null>(null);
    const [updateDialog, setUpdateDialog] = useState<{ orgId: number; orgName: string } | null>(null);
    const [updateVersion, setUpdateVersion] = useState('');
    const [updateImage, setUpdateImage] = useState('');
    const [sending, setSending] = useState(false);

    // Fetch without flipping the loading flag first: on mount it is already true.
    const fetchFleet = async () => {
        try {
            setFleet(await fleetApi.getStatus());
            setFailed(false);
        } catch {
            setFailed(true);
        } finally {
            setLoading(false);
        }
    };

    const load = () => {
        setLoading(true);
        return fetchFleet();
    };

    useEffect(() => { startLoad(fetchFleet); }, []);

    const handleRestart = async (orgId: number, orgName: string) => {
        // It restarts every service on the plant's box, which stops reading
        // the PLCs for a while: not something a stray click should do.
        if (!(await confirmAction({
            title: i18n.t('ask.restart_edge', { name: orgName }),
            description: i18n.t('ask.restart_edge_desc'),
            confirmLabel: i18n.t('ask.restart'),
            destructive: true,
        }))) return;
        setActionOrgId(orgId);
        try {
            await fleetApi.restartEdge(orgId);
            toast.success(t('fleetPage.restart_sent'));
        } catch {
            toast.error(t('fleetPage.restart_failed'));
        } finally {
            setActionOrgId(null);
        }
    };

    const handleUpdate = async () => {
        if (!updateDialog || !updateVersion.trim()) return;
        setSending(true);
        try {
            await fleetApi.updateEdge(updateDialog.orgId, updateVersion.trim(), updateImage.trim());
            toast.success(t('fleetPage.ota_sent', { name: updateDialog.orgName }));
            setUpdateDialog(null);
        } catch {
            toast.error(t('fleetPage.ota_failed'));
        } finally {
            setSending(false);
        }
    };

    const openUpdate = (org: EdgeStatus) => {
        setUpdateDialog({ orgId: org.org_id, orgName: org.org_name });
        setUpdateVersion('');
        setUpdateImage('');
    };

    const count = (state: ReturnType<typeof stateOf>) => (fleet ?? []).filter((o) => stateOf(o) === state).length;
    const offline = count('offline');

    return (
        <div className="space-y-6">
            <SettingsPageHeader
                title={t('fleetPage.title')}
                description={t('fleetPage.subtitle')}
                actions={<IconButton icon={RefreshCw} label={t('common.refresh')} variant="outline" onClick={() => void load()} disabled={loading} spin={loading} />}
            />

            {!fleet && loading && <PageSkeleton rows={6} />}
            {failed && !loading && <ErrorState title={t('fleetPage.load_failed')} onRetry={() => void load()} className={fleet ? 'py-4' : undefined} />}

            {fleet?.length === 0 && (
                <EmptyState icon={Server} title={t('fleetPage.empty')} description={t('fleetPage.empty_desc')} className="rounded-lg border bg-card" />
            )}
            {!!fleet?.length && (
                <>
                    <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                        <KpiTile label={t('fleetPage.total_orgs')} value={fleet.length} />
                        <KpiTile label={t('fleetPage.online')} value={count('online')} />
                        <KpiTile label={t('fleetPage.offline')} value={offline} tone={offline > 0 ? 'critical' : undefined} />
                        <KpiTile label={t('fleetPage.never')} value={count('never')} />
                    </KpiGrid>

                    <div className="overflow-hidden rounded-lg border bg-card">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('common.organization')}</TableHead>
                                    <TableHead>{t('fleetPage.col_status')}</TableHead>
                                    <TableHead>{t('fleetPage.col_last_ping')}</TableHead>
                                    <TableHead className="text-right">{t('nav.gateways')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {fleet.map((org) => {
                                    const state = stateOf(org);
                                    return (
                                        <TableRow key={org.org_id}>
                                            <TableCell>
                                                <div className="sm:min-w-44">
                                                    <div className="font-medium">{org.org_name}</div>
                                                    <div className="text-xs text-muted-foreground">{t('fleetPage.org_id', { id: org.org_id })}</div>
                                                </div>
                                            </TableCell>
                                            <TableCell>
                                                <StatusBadge tone={state === 'online' ? 'good' : state === 'offline' ? 'critical' : 'neutral'}>{t(`fleetPage.st_${state}`)}</StatusBadge>
                                            </TableCell>
                                            <TableCell className="whitespace-nowrap">
                                                {org.last_ping ? when(org.last_ping) : <span className="text-muted-foreground">–</span>}
                                            </TableCell>
                                            <TableCell className="text-right">{org.gateway_count}</TableCell>
                                            <TableCell className="text-right">
                                                <RowActions label={org.org_name} actions={[
                                                    { id: 'update', label: t('fleetPage.update'), icon: Upload, onSelect: () => openUpdate(org), primary: true },
                                                    { id: 'restart', label: t('fleetPage.restart'), icon: RotateCcw, onSelect: () => void handleRestart(org.org_id, org.org_name), destructive: true, separatorBefore: true, disabled: actionOrgId === org.org_id },
                                                ]} />
                                            </TableCell>
                                        </TableRow>
                                    );
                                })}
                            </TableBody>
                        </Table>
                    </div>
                </>
            )}

            <Dialog open={!!updateDialog} onOpenChange={(open) => !open && setUpdateDialog(null)}>
                <DialogContent className="sm:max-w-md">
                    <DialogHeader>
                        <DialogTitle>{t('fleetPage.ota_title', { name: updateDialog?.orgName })}</DialogTitle>
                    </DialogHeader>
                    <div className="space-y-4">
                        <Field label={t('fleetPage.version')} htmlFor="fleet-version">
                            <Input id="fleet-version" placeholder={t('fleetPage.version_ph')} value={updateVersion}
                                onChange={(e) => setUpdateVersion(e.target.value)} className="font-mono" />
                        </Field>
                        <Field label={t('fleetPage.image')} htmlFor="fleet-image" optional hint={t('fleetPage.image_hint')}>
                            <Input id="fleet-image" placeholder="ghcr.io/inferis995/openedge-driver-manager:v1.2.0" value={updateImage}
                                onChange={(e) => setUpdateImage(e.target.value)} className="font-mono" />
                        </Field>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setUpdateDialog(null)}>{t('common.cancel')}</Button>
                        <Button onClick={() => void handleUpdate()} disabled={!updateVersion.trim() || sending}>
                            {sending ? t('fleetPage.sending') : t('fleetPage.send_ota')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default FleetPage;
