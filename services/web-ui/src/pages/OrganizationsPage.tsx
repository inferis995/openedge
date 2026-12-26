import { useState, type FormEvent } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router-dom';
import { Building2, Plus } from '@/components/icons';
import { organizationsApi } from '@/api/organizations';
import { OrgMark } from '@/components/settings/OrgGeneralSettings';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { useOrganizations } from '@/hooks/useOrganizations';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { Organization } from '@/types';

function EdgeStatus({ orgId }: { orgId: number }) {
    const { t } = useTranslation();
    const { data } = useQuery({
        queryKey: ['edge-status', orgId],
        queryFn: () => organizationsApi.getEdgeStatus(orgId),
        refetchInterval: 30_000,
        staleTime: 20_000,
    });
    if (!data) return <span className="text-muted-foreground">–</span>;
    return <StatusBadge tone={data.online ? 'good' : 'neutral'}>{data.online ? t('organizationsPage.edge_online') : t('organizationsPage.edge_offline')}</StatusBadge>;
}

function NewOrganizationDialog({ onClose, create }: { onClose: () => void; create: (data: { name: string }) => Promise<unknown> }) {
    const { t } = useTranslation();
    const [name, setName] = useState('');
    const [saving, setSaving] = useState(false);
    const submit = async (e: FormEvent) => {
        e.preventDefault();
        if (!name.trim()) return;
        setSaving(true);
        try {
            await create({ name: name.trim() });
            onClose();
        } catch {
            // useOrganizations has already said why; the name stays to be corrected.
            setSaving(false);
        }
    };
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('organizationsPage.create_title')}</DialogTitle>
                    <DialogDescription>{t('organizationsPage.create_desc')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-6" onSubmit={(e) => void submit(e)}>
                    <Field label={t('organizationsPage.name')} htmlFor="name">
                        <Input id="name" value={name} onChange={(e) => setName(e.target.value)} placeholder={t('organizationsPage.name_placeholder')} autoFocus />
                    </Field>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={saving || !name.trim()}>{t('organizationsPage.create')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

const OrganizationsPage = () => {
    const navigate = useNavigate();
    const { t, i18n } = useTranslation();
    const { organizations, isLoading, error, refetch, create, remove } = useOrganizations();
    const { selectedOrgId, setSelectedOrgId } = useNavigationStore();
    const { isAdmin, isGlobalAdmin } = useAuthStore();
    const [creating, setCreating] = useState(false);

    const askDelete = async (org: Organization) => {
        if (await confirmAction({ title: t('ask.delete_named', { name: org.name }), description: t('ask.delete_org_desc'), destructive: true })) {
            try {
                await remove(org.id);
                // The other pages would go on asking for the data of an organization that is no more.
                if (selectedOrgId === org.id) setSelectedOrgId(null);
            } catch {
                // The hook has already said what went wrong.
            }
        }
    };
    const enter = (id: number) => {
        setSelectedOrgId(id);
        navigate('/sites');
    };
    const newButton = isAdmin() && <Button onClick={() => setCreating(true)}><Plus size={16} aria-hidden /> {t('organizationsPage.new')}</Button>;

    return (
        <div className="space-y-6">
            <SettingsPageHeader
                title={t('nav.organizations')}
                description={t('organizationsPage.subtitle')}
                secondaryActions={isGlobalAdmin() && <Button variant="outline" asChild><Link to="/fleet">{t('orgSettings.fleet')}</Link></Button>}
                actions={newButton}
            />
            <QueryState isLoading={isLoading} error={organizations.length ? undefined : error} onRetry={() => void refetch()}>
                <div className="overflow-hidden rounded-lg border bg-card">
                    {organizations.length === 0 ? (
                        <EmptyState icon={Building2} title={t('organizationsPage.empty')} description={t('organizationsPage.create_desc')} action={newButton} />
                    ) : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('common.organization')}</TableHead>
                                    <TableHead>{t('organizationsPage.col_id')}</TableHead>
                                    <TableHead>{t('settings.item.edge')}</TableHead>
                                    <TableHead>{t('organizationsPage.col_created')}</TableHead>
                                    <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {organizations.map((org) => (
                                    <TableRow key={org.id}>
                                        <TableCell>
                                            <div className="flex min-w-0 items-center gap-3">
                                                <OrgMark org={org} />
                                                <span className="font-medium">{org.name}</span>
                                            </div>
                                        </TableCell>
                                        <TableCell className="text-muted-foreground">{org.id}</TableCell>
                                        <TableCell><EdgeStatus orgId={org.id} /></TableCell>
                                        <TableCell className="whitespace-nowrap">
                                            {new Date(org.created_at).toLocaleDateString(i18n.language, { year: 'numeric', month: 'long', day: 'numeric' })}
                                        </TableCell>
                                        <TableCell>
                                            <RowActions label={org.name} actions={[
                                                { id: 'enter', label: t('organizationsPage.enter'), primary: true, onSelect: () => enter(org.id) },
                                                ...(isAdmin() ? [
                                                    { id: 'settings', label: t('orgSettings.open'), onSelect: () => navigate(`/organizations/${org.id}/settings`) },
                                                    { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void askDelete(org) },
                                                ] : []),
                                            ]} />
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
            {creating && <NewOrganizationDialog create={create} onClose={() => setCreating(false)} />}
        </div>
    );
};

export default OrganizationsPage;
