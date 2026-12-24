import { useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { useSites } from '@/hooks/useSites';
import { useAreas } from '@/hooks/useAreas';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useAuthStore } from '@/stores/useAuthStore';
import { areasApi } from '@/api/areas';
import { sitesApi } from '@/api/sites';
import { MapPin, Plus } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { cn } from '@/lib/utils';
import { Textarea } from '@/components/ui/textarea';
import { Fold } from '@/components/gateways/formParts';
import { RowActions } from '@/components/table/RowActions';
import { confirmAction } from '@/lib/confirm';
import type { Area, CreateAreaDto } from '@/types';
import i18n from '@/i18n';

// A quick look that the pasted text is a GeoJSON geometry or Feature: whether
// it is valid is the server's to say (400), this only keeps out what is not JSON.
function looksLikeGeoJSON(text: string): boolean {
    const s = text.trim();
    if (!s) return true; // empty: no boundary
    try {
        const doc = JSON.parse(s) as { type?: string };
        return typeof doc.type === 'string';
    } catch {
        return false;
    }
}

interface Draft {
    /** Null for a new area. */
    id: number | null;
    siteId: string;
    name: string;
    boundary: string;
}

const AreasPage = () => {
    const navigate = useNavigate();
    const { t } = useTranslation();
    const { selectedSiteId, selectedOrgId, setSelectedSiteId, setSelectedAreaId } = useNavigationStore();
    const ofSite = useAreas(selectedSiteId);
    // With no site picked, every area of the organization: the page used to
    // say "no areas" to whoever came from the menu.
    const everywhere = useQuery({
        queryKey: ['areas', 'all', selectedOrgId],
        queryFn: () => areasApi.getAll(),
        enabled: !selectedSiteId,
    });
    const { areas, isLoading, isError, error, refetch } = selectedSiteId ? ofSite : { ...everywhere, areas: everywhere.data ?? [] };
    const { create, remove, update } = ofSite;
    const { sites } = useSites(selectedOrgId);
    const { isAdmin, isGlobalAdmin, isOrgAdmin } = useAuthStore();
    // Only a global admin and the admin of the organization change an area's
    // boundary; the others read.
    const canEdit = isAdmin() && (isGlobalAdmin() || isOrgAdmin());

    const [draft, setDraft] = useState<Draft | null>(null);
    const [boundaryError, setBoundaryError] = useState(false);
    const patch = (p: Partial<Draft>) => setDraft((d) => (d ? { ...d, ...p } : d));

    const openCreate = () => {
        setBoundaryError(false);
        setDraft({ id: null, siteId: selectedSiteId ? String(selectedSiteId) : sites.length === 1 ? String(sites[0].id) : '', name: '', boundary: '' });
    };
    const openEdit = (area: Area) => {
        setBoundaryError(false);
        setDraft({ id: area.id, siteId: String(area.site_id), name: area.name, boundary: area.boundary ? JSON.stringify(area.boundary, null, 2) : '' });
    };

    const handleSave = async (e: FormEvent) => {
        e.preventDefault();
        if (!draft || !draft.name || !draft.siteId) return;
        const text = draft.boundary.trim();
        if (text && !looksLikeGeoJSON(text)) {
            setBoundaryError(true);
            return;
        }
        const boundary = text ? (JSON.parse(text) as Record<string, unknown>) : null;

        try {
            if (draft.id !== null) {
                // boundary: null removes the outline, so an emptied field is sent as null.
                await update({ id: draft.id, data: { name: draft.name, boundary } });
            } else {
                let org_id = selectedOrgId || undefined;
                // The site says whose it is: the selection may be another organization's.
                try {
                    org_id = (await sitesApi.get(parseInt(draft.siteId))).org_id;
                } catch (err) {
                    console.error('Could not fetch site details', err);
                }
                const dto: CreateAreaDto & { boundary?: Record<string, unknown> } = { site_id: parseInt(draft.siteId), name: draft.name, org_id };
                if (boundary) dto.boundary = boundary;
                await create(dto);
            }
            setDraft(null);
        } catch (err) {
            console.error('Failed to save area', err);
        }
    };

    const handleDelete = async (area: Area) => {
        if (await confirmAction({ title: i18n.t('ask.delete_area', { name: area.name }), description: i18n.t('ask.delete_area_desc'), destructive: true })) {
            try {
                await remove(area.id);
            } catch (error) {
                console.error('Failed to delete area', error);
            }
        }
    };

    const handleSelect = (area: Area) => {
        if (area.site_id !== selectedSiteId) setSelectedSiteId(area.site_id);
        setSelectedAreaId(area.id);
        navigate('/gateways');
    };

    if (isLoading) return <PageSkeleton />;
    if (isError) return <ErrorState title={t('shell.state.error_title')} error={error} onRetry={() => void refetch()} />;

    return (
        <div className="space-y-4">
            <PageHeader
                title={t('nav.areas')}
                description={t('areas.subtitle')}
                actions={isAdmin() && (areas.length > 0 || sites.length === 0) && (
                    <Button onClick={openCreate}><Plus size={16} aria-hidden /> {t('areas.add')}</Button>
                )}
            />

            {(sites.length > 1 || selectedSiteId) && (
                <Toolbar>
                    <Select value={selectedSiteId ? String(selectedSiteId) : 'all'} onValueChange={(v) => setSelectedSiteId(v === 'all' ? null : Number(v))}>
                        <SelectTrigger className="w-full sm:w-72" aria-label={t('common.site')}><SelectValue /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="all">{t('areas.all_sites')}</SelectItem>
                            {sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                        </SelectContent>
                    </Select>
                </Toolbar>
            )}

            {areas.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState
                        icon={MapPin}
                        title={t('empty.areas_title')}
                        description={sites.length > 0 ? t('empty.areas_desc') : t('empty.areas_pick_site')}
                        action={sites.length === 0
                            ? <Button variant="outline" onClick={() => navigate('/sites')}>{t('empty.go_sites')}</Button>
                            : isAdmin() ? <Button onClick={openCreate}>{t('empty.areas_create')}</Button> : undefined}
                    />
                </div>
            ) : (
                <div className="rounded-lg border bg-card">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('common.name')}</TableHead>
                                <TableHead>{t('common.site')}</TableHead>
                                <TableHead>{t('areas.boundary_short')}</TableHead>
                                <TableHead>{t('common.created_at')}</TableHead>
                                <TableHead className="text-right">ID</TableHead>
                                <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {areas.map((area) => (
                                <TableRow key={area.id} className="cursor-pointer" onClick={() => handleSelect(area)}>
                                    <TableCell>
                                        <button type="button" className="text-left font-medium hover:underline max-sm:text-right"
                                            onClick={(e) => { e.stopPropagation(); handleSelect(area); }}>
                                            {area.name}
                                        </button>
                                    </TableCell>
                                    <TableCell>{sites.find((s) => s.id === area.site_id)?.name || area.site_id}</TableCell>
                                    <TableCell className={cn('text-muted-foreground', !area.boundary && 'max-sm:hidden!')}>{area.boundary ? t('areas.boundary_drawn') : '–'}</TableCell>
                                    <TableCell className="text-muted-foreground max-sm:hidden!">{new Date(area.created_at).toLocaleDateString(i18n.language)}</TableCell>
                                    <TableCell className="text-right text-muted-foreground max-sm:hidden!">{area.id}</TableCell>
                                    <TableCell className="text-right">
                                        <RowActions label={area.name} actions={[
                                            { id: 'gateways', label: t('areas.open_gateways'), primary: true, onSelect: () => handleSelect(area) },
                                            ...(isAdmin() ? [
                                                { id: 'edit', label: t('common.edit'), onSelect: () => openEdit(area) },
                                                { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void handleDelete(area) },
                                            ] : []),
                                        ]} />
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}

            <Dialog open={!!draft} onOpenChange={(open) => { if (!open) setDraft(null); }}>
                <DialogContent {...(draft?.id != null ? { 'aria-describedby': undefined } : {})}>
                    <DialogHeader>
                        <DialogTitle>{draft?.id != null ? t('areas.edit_title') : t('areas.create_title')}</DialogTitle>
                        {draft?.id == null && <DialogDescription>{t('areas.create_desc')}</DialogDescription>}
                    </DialogHeader>
                    {draft && (
                        <form onSubmit={handleSave} className="grid gap-4">
                            <Field label={t('areas.name')} htmlFor="area-name">
                                <Input id="area-name" autoFocus value={draft.name} onChange={(e) => patch({ name: e.target.value })} placeholder={t('areas.name_placeholder')} />
                            </Field>
                            {draft.id === null && (
                                <Field label={t('common.site')} htmlFor="area-site">
                                    <Select value={draft.siteId} onValueChange={(v) => patch({ siteId: v })}>
                                        <SelectTrigger id="area-site"><SelectValue placeholder={t('common.select_site')} /></SelectTrigger>
                                        <SelectContent>
                                            {sites.map((site) => <SelectItem key={site.id} value={site.id.toString()}>{site.name}</SelectItem>)}
                                        </SelectContent>
                                    </Select>
                                </Field>
                            )}
                            {canEdit && (
                                <Fold title={t('areas.boundary')} summary={t(draft.boundary ? 'areas.boundary_drawn' : 'areas.boundary_none')} defaultOpen={!!draft.boundary}>
                                    <Field label="GeoJSON" htmlFor="area-boundary" hint={t('areas.boundary_hint')}
                                        error={boundaryError ? t('areas.boundary_invalid') : undefined}>
                                        <Textarea id="area-boundary" rows={7} className="font-mono text-xs" spellCheck={false}
                                            value={draft.boundary} aria-invalid={boundaryError}
                                            onChange={(e) => { patch({ boundary: e.target.value }); setBoundaryError(false); }}
                                            placeholder={t('areas.boundary_placeholder')} />
                                    </Field>
                                </Fold>
                            )}
                            <DialogFooter>
                                <Button type="button" variant="outline" onClick={() => setDraft(null)}>{t('common.cancel')}</Button>
                                <Button type="submit" disabled={!draft.name || !draft.siteId}>{draft.id !== null ? t('common.save') : t('areas.save_create')}</Button>
                            </DialogFooter>
                        </form>
                    )}
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default AreasPage;
