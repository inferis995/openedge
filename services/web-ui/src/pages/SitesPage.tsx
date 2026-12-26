import { useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { useSites } from '@/hooks/useSites';
import { useOrganizations } from '@/hooks/useOrganizations';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useAuthStore } from '@/stores/useAuthStore';
import { Factory, Plus } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RowActions } from '@/components/table/RowActions';
import { TimezoneField } from '@/components/settings/TimezoneField';
import { isValidTimeZone } from '@/components/settings/timezones';
import { confirmAction } from '@/lib/confirm';
import i18n from '@/i18n';

const SitesPage = () => {
    const navigate = useNavigate();
    const { t } = useTranslation();
    const { selectedOrgId, selectedSiteId, setSelectedSiteId } = useNavigationStore();
    const { sites, isLoading, isError, error, refetch, create, remove, update } = useSites(selectedOrgId);
    const { organizations } = useOrganizations();
    const { isAdmin, isGlobalAdmin } = useAuthStore();
    const orgZone = organizations.find((o) => o.id === selectedOrgId)?.timezone;
    const orgZoneLabel = orgZone ? t('settingsUx.tz.org_zone', { zone: orgZone }) : t('settingsUx.tz.server');

    const [isOpen, setIsOpen] = useState(false);
    const [newSiteName, setNewSiteName] = useState('');
    const [selectedOrgForCreate, setSelectedOrgForCreate] = useState('');
    const [editingSite, setEditingSite] = useState<{ id: number; name: string; timezone: string } | null>(null);

    const openCreate = () => {
        // The organization of now, not of when the page was opened.
        setSelectedOrgForCreate(selectedOrgId ? String(selectedOrgId) : '');
        setIsOpen(true);
    };

    const handleCreate = async (e: FormEvent) => {
        e.preventDefault();
        if (!newSiteName || !selectedOrgForCreate) return;
        try {
            await create({ org_id: parseInt(selectedOrgForCreate), name: newSiteName });
            setIsOpen(false);
            setNewSiteName('');
        } catch (error) {
            console.error('Failed to create site', error);
        }
    };

    const handleDelete = async (site: { id: number; name: string }) => {
        if (await confirmAction({ title: i18n.t('ask.delete_site', { name: site.name }), description: i18n.t('ask.delete_site_desc'), destructive: true })) {
            try {
                await remove(site.id);
                // Otherwise the pages under it go on asking for a site that is gone.
                if (selectedSiteId === site.id) setSelectedSiteId(null);
            } catch (error) {
                console.error('Failed to delete site', error);
            }
        }
    };

    const handleSelect = (id: number) => {
        setSelectedSiteId(id);
        navigate('/areas');
    };

    const editZone = (editingSite?.timezone ?? '').trim();
    const zoneOk = editZone === '' || isValidTimeZone(editZone);

    const handleUpdate = async (e: FormEvent) => {
        e.preventDefault();
        if (!editingSite || !editingSite.name || !zoneOk) return;
        try {
            await update({ id: editingSite.id, data: { name: editingSite.name, timezone: editZone } });
            setEditingSite(null);
        } catch (error) {
            console.error('Failed to update site', error);
        }
    };

    if (isLoading) return <PageSkeleton />;
    if (isError) return <ErrorState title={t('shell.state.error_title')} error={error} onRetry={() => void refetch()} />;

    // The same organization on every row says nothing: only who sees several has the column.
    const showOrg = isGlobalAdmin();

    return (
        <div className="space-y-4">
            <PageHeader
                title={t('nav.sites')}
                description={t('sites.subtitle')}
                actions={isAdmin() && (sites.length > 0 || !selectedOrgId) && (
                    <Button onClick={openCreate}><Plus size={16} aria-hidden /> {t('sites.add')}</Button>
                )}
            />

            {sites.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState
                        icon={Factory}
                        title={t('empty.sites_title')}
                        description={selectedOrgId ? t('empty.sites_desc') : t('empty.sites_pick_org')}
                        action={selectedOrgId && isAdmin() ? <Button onClick={openCreate}>{t('empty.sites_create')}</Button> : undefined}
                    />
                </div>
            ) : (
                <div className="overflow-hidden rounded-lg border bg-card">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('common.name')}</TableHead>
                                {showOrg && <TableHead>{t('common.organization')}</TableHead>}
                                <TableHead>{t('settingsUx.tz.label')}</TableHead>
                                <TableHead>{t('common.created_at')}</TableHead>
                                <TableHead className="text-right">ID</TableHead>
                                <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {sites.map((site) => (
                                <TableRow key={site.id} className="cursor-pointer" onClick={() => handleSelect(site.id)}>
                                    <TableCell>
                                        <button type="button" className="text-left font-medium hover:underline"
                                            onClick={(e) => { e.stopPropagation(); handleSelect(site.id); }}>
                                            {site.name}
                                        </button>
                                    </TableCell>
                                    {showOrg && <TableCell>{organizations.find((o) => o.id === site.org_id)?.name || site.org_id}</TableCell>}
                                    <TableCell className={site.timezone ? undefined : 'text-muted-foreground'}>{site.timezone || orgZone || t('sites.server_zone')}</TableCell>
                                    <TableCell className="text-muted-foreground max-sm:hidden!">{new Date(site.created_at).toLocaleDateString(i18n.language)}</TableCell>
                                    <TableCell className="text-right text-muted-foreground max-sm:hidden!">{site.id}</TableCell>
                                    <TableCell className="text-right">
                                        <RowActions label={site.name} actions={[
                                            { id: 'areas', label: t('sites.open_areas'), primary: true, onSelect: () => handleSelect(site.id) },
                                            ...(isAdmin() ? [
                                                { id: 'edit', label: t('common.edit'), onSelect: () => setEditingSite({ id: site.id, name: site.name, timezone: site.timezone ?? '' }) },
                                                { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void handleDelete(site) },
                                            ] : []),
                                        ]} />
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}

            <Dialog open={isOpen} onOpenChange={setIsOpen}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{t('sites.create_title')}</DialogTitle>
                        <DialogDescription>{t('sites.create_desc')}</DialogDescription>
                    </DialogHeader>
                    <form onSubmit={handleCreate} className="grid gap-4">
                        <Field label={t('sites.name')} htmlFor="name">
                            <Input id="name" autoFocus value={newSiteName} onChange={(e) => setNewSiteName(e.target.value)} placeholder={t('sites.name_placeholder')} />
                        </Field>
                        {(organizations.length > 1 || !selectedOrgForCreate) && (
                            <Field label={t('common.organization')} htmlFor="org">
                                <Select value={selectedOrgForCreate} onValueChange={setSelectedOrgForCreate}>
                                    <SelectTrigger id="org"><SelectValue placeholder={t('common.select_organization')} /></SelectTrigger>
                                    <SelectContent>
                                        {organizations.map((org) => <SelectItem key={org.id} value={org.id.toString()}>{org.name}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </Field>
                        )}
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setIsOpen(false)}>{t('common.cancel')}</Button>
                            <Button type="submit" disabled={!newSiteName || !selectedOrgForCreate}>{t('sites.save_create')}</Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            <Dialog open={!!editingSite} onOpenChange={(open) => { if (!open) setEditingSite(null); }}>
                <DialogContent aria-describedby={undefined}>
                    <DialogHeader>
                        <DialogTitle>{t('sites.edit_title')}</DialogTitle>
                    </DialogHeader>
                    <form onSubmit={handleUpdate} className="grid gap-4">
                        <Field label={t('sites.name')} htmlFor="edit-name">
                            <Input id="edit-name" value={editingSite?.name || ''} placeholder={t('sites.name_placeholder')}
                                onChange={(e) => setEditingSite((prev) => (prev ? { ...prev, name: e.target.value } : null))} />
                        </Field>
                        <Field label={t('settingsUx.tz.label')} htmlFor="edit-timezone">
                            <TimezoneField id="edit-timezone" value={editingSite?.timezone ?? ''} fallback={orgZoneLabel}
                                onChange={(v) => setEditingSite((prev) => (prev ? { ...prev, timezone: v } : null))} />
                        </Field>
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setEditingSite(null)}>{t('common.cancel')}</Button>
                            <Button type="submit" disabled={!editingSite?.name || !zoneOk}>{t('common.save')}</Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default SitesPage;
