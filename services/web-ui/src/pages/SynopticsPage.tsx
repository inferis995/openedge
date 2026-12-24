import { useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
    Plus, Trash2, Pencil, Monitor, LayoutTemplate, Factory, MapPin, Pin, PinOff,
    ChevronRight, ChevronDown, FolderOpen, Folder,
} from '@/components/icons';
import { synopticsApi, Synoptic } from '@/api/synoptics';
import { sitesApi } from '@/api/sites';
import { areasApi } from '@/api/areas';
import { Site, Area } from '@/types';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Card, CardContent } from '@/components/ui/card';
import {
    Dialog, DialogContent, DialogHeader, DialogTitle, DialogFooter,
} from '@/components/ui/dialog';
import {
    Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select';
import { cn } from '@/lib/utils';
import { SynopticWidgetView } from '@/components/synoptics/SynopticWidget';
import { PLANT_BACKGROUND, plantScreen } from '@/components/synoptics/plantColors';
import { usePinnedSynoptics } from '@/hooks/usePinnedSynoptics';
import { confirmAction } from '@/lib/confirm';
import i18n from '@/i18n';
import { useTranslation } from 'react-i18next';
import { SYNOPTIC_TEMPLATES, templateLayout, type SynopticTemplateId } from '@/components/synoptics/templates';
import { startLoad } from '@/lib/startLoad';
import { showApiError } from '@/lib/api-error-handler';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';

// Scope of the currently selected tree node — drives the right-hand panel and
// pre-fills the "new synoptic" dialog so a page is filed under the right line.
type NodeScope =
    | { kind: 'all' }
    | { kind: 'site'; siteId: number }
    | { kind: 'area'; siteId: number; areaId: number }
    | { kind: 'general' }; // synoptics with no site/area

function TreeRow({ label, depth, active, count, icon, expandable, isExpanded, onToggle, onClick }: {
    label: string; depth: number; active: boolean; count: number;
    icon: React.ReactNode; expandable?: boolean; isExpanded?: boolean;
    onToggle?: () => void; onClick: () => void;
}) {
    return (
        <div
            onClick={onClick}
            className={cn('flex items-center gap-1 py-1.5 pr-2 rounded-md cursor-pointer text-sm hover:bg-muted/60 transition-colors',
                active && 'bg-primary/10 text-primary font-medium')}
            style={{ paddingLeft: 8 + depth * 14 }}
        >
            {expandable ? (
                <button onClick={(e) => { e.stopPropagation(); onToggle?.(); }} className="p-0.5 -ml-1 text-muted-foreground hover:text-foreground">
                    {isExpanded ? <ChevronDown size={16} /> : <ChevronRight size={16} />}
                </button>
            ) : <span className="w-3.5" />}
            {icon}
            <span className="truncate flex-1">{label}</span>
            {count > 0 && <span className="text-xs text-muted-foreground tabular-nums">{count}</span>}
        </div>
    );
}

function SynopticThumb({ s, h = 130 }: { s: Synoptic; h?: number }) {
    const w = h * (s.canvas_w / s.canvas_h);
    const scale = Math.min(w / s.canvas_w, h / s.canvas_h);
    return (
        <div className={cn('relative overflow-hidden rounded-sm border', plantScreen(s.background_color))} style={{ width: w, height: h, background: s.background_color }}>
            <div style={{ width: s.canvas_w, height: s.canvas_h, transform: `scale(${scale})`, transformOrigin: 'top left' }}>
                {(s.layout || []).map(wdg => (
                    <div key={wdg.id} className="absolute" style={{ left: wdg.x, top: wdg.y, width: wdg.w, height: wdg.h, transform: wdg.rotation ? `rotate(${wdg.rotation}deg)` : undefined }}>
                        <SynopticWidgetView widget={wdg} />
                    </div>
                ))}
            </div>
        </div>
    );
}

const SynopticsPage = () => {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const { isAdmin } = useAuthStore();
    const { selectedOrgId } = useNavigationStore();

    const [sites, setSites] = useState<Site[]>([]);
    const [areas, setAreas] = useState<Area[]>([]);
    const [items, setItems] = useState<Synoptic[]>([]);
    const [isLoading, setIsLoading] = useState(true);
    const [loadError, setLoadError] = useState<unknown>(null);
    const [expanded, setExpanded] = useState<Set<string>>(new Set());
    const { pins: pinnedIds, toggle: togglePin } = usePinnedSynoptics();
    const [scope, setScope] = useState<NodeScope>({ kind: 'all' });

    // Create dialog
    const [isOpen, setIsOpen] = useState(false);
    const [name, setName] = useState('');
    const [creating, setCreating] = useState(false);
    const [description, setDescription] = useState('');
    const [template, setTemplate] = useState<SynopticTemplateId>('blank');
    const [formSiteId, setFormSiteId] = useState<string>('none');
    const [formAreaId, setFormAreaId] = useState<string>('none');

    const load = async () => {
        try {
            const [siteList, areaList, synRes] = await Promise.all([
                selectedOrgId ? sitesApi.getAll(selectedOrgId) : Promise.resolve([]),
                areasApi.getAll().catch(() => []),
                synopticsApi.list(),
            ]);
            setSites(siteList);
            setAreas(areaList);
            setItems(synRes.items);
            setLoadError(null);
        } catch (e) {
            setLoadError(e);
        } finally {
            setIsLoading(false);
        }
    };

    // eslint-disable-next-line react-hooks/exhaustive-deps -- reload on org change; load reads current filters by design
    useEffect(() => { startLoad(load); }, [selectedOrgId]);

    const areasBySite = useMemo(() => {
        const m = new Map<number, Area[]>();
        areas.forEach(a => {
            const arr = m.get(a.site_id);
            if (arr) arr.push(a);
            else m.set(a.site_id, [a]);
        });
        return m;
    }, [areas]);

    const countFor = (scope: NodeScope): number =>
        items.filter(s => matchesScope(s, scope)).length;

    const visibleItems = useMemo(
        () => items.filter(s => matchesScope(s, scope)),
        [items, scope],
    );

    const toggle = (key: string) =>
        setExpanded(prev => {
            const next = new Set(prev);
            if (next.has(key)) { next.delete(key); } else { next.add(key); }
            return next;
        });

    const openCreate = () => {
        // Pre-fill site/area from the currently selected node.
        if (scope.kind === 'area') { setFormSiteId(String(scope.siteId)); setFormAreaId(String(scope.areaId)); }
        else if (scope.kind === 'site') { setFormSiteId(String(scope.siteId)); setFormAreaId('none'); }
        else { setFormSiteId('none'); setFormAreaId('none'); }
        setName('');
        setDescription('');
        setIsOpen(true);
    };

    const handleCreate = async () => {
        // One page per click: a double click used to create two.
        if (!name.trim() || creating) return;
        setCreating(true);
        try {
            const { id } = await synopticsApi.create({
                name: name.trim(), description,
                site_id: formSiteId === 'none' ? null : Number(formSiteId),
                area_id: formAreaId === 'none' ? null : Number(formAreaId),
                background_color: PLANT_BACKGROUND, canvas_w: 1280, canvas_h: 720, layout: templateLayout(template),
            });
            setIsOpen(false);
            navigate(`/synoptics/${id}/edit`);
        } catch (e) {
            // A taken name, for one, is the user's to fix: say so.
            showApiError(e, t('synopticsPage.create_failed'));
        } finally {
            setCreating(false);
        }
    };

    const handleDelete = async (e: React.MouseEvent, id: number) => {
        e.stopPropagation();
        // Buttons on other pages that open this one would lead nowhere: name
        // them before the user decides.
        const linking = items.filter(s => s.id !== id && (s.layout ?? []).some(w => w.config?.navigateSynopticId === id)).map(s => s.name);
        const description = linking.length > 0
            ? `${i18n.t('synopticsPage.delete_linked', { pages: linking.join(', ') })} ${i18n.t('ask.irreversible')}`
            : i18n.t('ask.irreversible');
        if (!(await confirmAction({ title: i18n.t('ask.delete_synoptic'), description, destructive: true }))) return;
        try {
            await synopticsApi.remove(id);
        } catch (err) {
            showApiError(err, t('synopticsPage.delete_failed'));
        }
        startLoad(load);
    };

    if (isLoading) {
        return <PageSkeleton variant="cards" />;
    }
    if (loadError) {
        return <ErrorState title={t('coreTables.synoptics.load_error')} error={loadError} onRetry={() => { setIsLoading(true); startLoad(load); }} />;
    }

    const scopeTitle = (): string => {
        if (scope.kind === 'all') return t('synopticsPage.all');
        if (scope.kind === 'general') return t('synopticsPage.general_long');
        if (scope.kind === 'site') return sites.find(s => s.id === scope.siteId)?.name || t('common.site');
        return areas.find(a => a.id === scope.areaId)?.name || t('common.area');
    };

    return (
        <div className="space-y-4">
            <PageHeader
                title={t('nav.synoptics')}
                description={t('synopticsPage.subtitle')}
                actions={<>
                {isAdmin() && (
                    <Button onClick={openCreate}><Plus size={16} /> {t('synopticsPage.new')}</Button>
                )}
                </>}
            />

            <div className="grid grid-cols-1 lg:grid-cols-[260px_1fr] gap-4">
                {/* Work tree */}
                <Card className="h-fit">
                    <CardContent className="p-2">
                        <TreeRow label={t('synopticsPage.all')} depth={0} active={scope.kind === 'all'}
                            count={items.length} icon={<LayoutTemplate size={16} className="text-muted-foreground" />}
                            onClick={() => setScope({ kind: 'all' })} />

                        {sites.map(site => {
                            const siteAreas = areasBySite.get(site.id) || [];
                            const key = `site-${site.id}`;
                            const isExp = expanded.has(key);
                            return (
                                <div key={site.id}>
                                    <TreeRow label={site.name} depth={0}
                                        active={scope.kind === 'site' && scope.siteId === site.id}
                                        count={countFor({ kind: 'site', siteId: site.id })}
                                        icon={<Factory size={16} className="text-muted-foreground" />}
                                        expandable={siteAreas.length > 0} isExpanded={isExp}
                                        onToggle={() => toggle(key)}
                                        onClick={() => setScope({ kind: 'site', siteId: site.id })} />
                                    {isExp && siteAreas.map(area => (
                                        <TreeRow key={area.id} label={area.name} depth={1}
                                            active={scope.kind === 'area' && scope.areaId === area.id}
                                            count={countFor({ kind: 'area', siteId: site.id, areaId: area.id })}
                                            icon={<MapPin size={16} className="text-muted-foreground" />}
                                            onClick={() => setScope({ kind: 'area', siteId: site.id, areaId: area.id })} />
                                    ))}
                                </div>
                            );
                        })}

                        <TreeRow label={t('synopticsPage.general')} depth={0} active={scope.kind === 'general'}
                            count={countFor({ kind: 'general' })}
                            icon={<Folder size={16} className="text-muted-foreground" />}
                            onClick={() => setScope({ kind: 'general' })} />
                    </CardContent>
                </Card>

                {/* Content: synoptic pages under the selected node */}
                <div className="space-y-3">
                    <div className="flex items-center gap-2 text-sm text-muted-foreground px-1">
                        <FolderOpen size={16} />
                        <span className="font-medium text-foreground">{scopeTitle()}</span>
                        <span>· {t('synopticsPage.page_count', { count: visibleItems.length })}</span>
                        {isAdmin() && (
                            <Button variant="ghost" size="sm" className="ml-auto sm:h-7" onClick={openCreate}>
                                <Plus size={16} /> {t('synopticsPage.add_here')}
                            </Button>
                        )}
                    </div>

                    {visibleItems.length === 0 ? (
                        <Card>
                            <EmptyState icon={LayoutTemplate}
                                title={items.length === 0 ? t('coreTables.synoptics.empty_title') : t('synopticsPage.empty')}
                                description={t('coreTables.synoptics.empty_desc')}
                                action={isAdmin() ? (
                                    <Button onClick={openCreate}><Plus size={16} aria-hidden /> {t('coreTables.synoptics.empty_cta')}</Button>
                                ) : undefined} />
                        </Card>
                    ) : (
                        <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
                            {visibleItems.map(s => (
                                <Card key={s.id} className="overflow-hidden hover:shadow-md transition-shadow cursor-pointer" onClick={() => navigate(`/synoptics/${s.id}`)}>
                                    <div className="flex items-center justify-center bg-muted/30 p-2">
                                        <SynopticThumb s={s} />
                                    </div>
                                    <CardContent className="p-3 flex items-center justify-between gap-2">
                                        <div className="min-w-0">
                                            <p className="font-semibold truncate">{s.name}</p>
                                            <p className="text-xs text-muted-foreground truncate">{s.description || t('synopticsPage.widget_count', { count: (s.layout || []).length })}</p>
                                        </div>
                                        <div className="flex items-center gap-1 shrink-0">
                                            <Button variant="ghost" size="icon" className="h-10 sm:h-8 w-10 sm:w-8" title={t(pinnedIds.includes(s.id) ? 'synopticEditor.unpin' : 'synopticEditor.pin')} onClick={(e) => { e.stopPropagation(); togglePin(s.id); }}>
                                                {pinnedIds.includes(s.id) ? <PinOff size={16} className="text-primary" /> : <Pin size={16} />}
                                            </Button>
                                            <Button variant="ghost" size="icon" className="h-10 sm:h-8 w-10 sm:w-8" title={t('synopticsPage.view')} onClick={(e) => { e.stopPropagation(); navigate(`/synoptics/${s.id}`); }}>
                                                <Monitor size={16} />
                                            </Button>
                                            {isAdmin() && (
                                                <>
                                                    <Button variant="ghost" size="icon" className="h-10 sm:h-8 w-10 sm:w-8" title={t('common.edit')} onClick={(e) => { e.stopPropagation(); navigate(`/synoptics/${s.id}/edit`); }}>
                                                        <Pencil size={16} />
                                                    </Button>
                                                    <Button variant="ghost" size="icon" className="h-10 sm:h-8 w-10 sm:w-8 text-destructive hover:text-destructive hover:bg-destructive/10" title={t('common.delete')} onClick={(e) => handleDelete(e, s.id)}>
                                                        <Trash2 size={16} />
                                                    </Button>
                                                </>
                                            )}
                                        </div>
                                    </CardContent>
                                </Card>
                            ))}
                        </div>
                    )}
                </div>
            </div>

            {/* Create dialog */}
            <Dialog open={isOpen} onOpenChange={setIsOpen}>
                <DialogContent>
                    <DialogHeader><DialogTitle>{t('synopticsPage.new')}</DialogTitle></DialogHeader>
                    <div className="grid gap-4 py-2">
                        <div className="grid gap-2">
                            <Label htmlFor="syn-name">{t('common.name')}</Label>
                            <Input id="syn-name" value={name} onChange={e => setName(e.target.value)} placeholder={t('synopticsPage.name_placeholder')} />
                        </div>
                        <div className="grid gap-2">
                            <Label htmlFor="syn-desc">{t('synopticsPage.description')}</Label>
                            <Input id="syn-desc" value={description} onChange={e => setDescription(e.target.value)} placeholder={t('synopticsPage.optional')} />
                        </div>
                        <div className="grid gap-2">
                            <Label className="text-xs">{t('synopticTemplates.pick')}</Label>
                            <div className="grid grid-cols-2 gap-2">
                                {SYNOPTIC_TEMPLATES.map((id) => (
                                    <button key={id} type="button" onClick={() => setTemplate(id)}
                                        className={`rounded-md border p-2.5 text-left text-xs transition-colors ${template === id ? 'border-primary bg-primary/5' : 'hover:bg-muted/50'}`}>
                                        <p className="font-medium text-sm">{t(`synopticTemplates.${id}`)}</p>
                                        <p className="text-muted-foreground">{t(`synopticTemplates.${id}_desc`)}</p>
                                    </button>
                                ))}
                            </div>
                            {template !== 'blank' && <p className="text-xs text-muted-foreground">{t('synopticTemplates.after')}</p>}
                        </div>
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                            <div className="grid gap-2">
                                <Label className="text-xs">{t('common.site')}</Label>
                                <Select value={formSiteId} onValueChange={(v) => { setFormSiteId(v); setFormAreaId('none'); }}>
                                    <SelectTrigger><SelectValue placeholder={t('common.site')} /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="none">{t('synopticsPage.none_site')}</SelectItem>
                                        {sites.map(s => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </div>
                            <div className="grid gap-2">
                                <Label className="text-xs">{t('synopticsPage.line_area')}</Label>
                                <Select value={formAreaId} onValueChange={setFormAreaId} disabled={formSiteId === 'none'}>
                                    <SelectTrigger><SelectValue placeholder={t('common.area')} /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="none">{t('synopticsPage.none_area')}</SelectItem>
                                        {(areasBySite.get(Number(formSiteId)) || []).map(a => <SelectItem key={a.id} value={String(a.id)}>{a.name}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </div>
                        </div>
                    </div>
                    <DialogFooter><Button onClick={handleCreate} disabled={creating || !name.trim()}>{t('synopticsPage.create_open')}</Button></DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

// Whether a synoptic belongs to the given tree node scope.
function matchesScope(s: Synoptic, scope: NodeScope): boolean {
    switch (scope.kind) {
        case 'all': return true;
        case 'general': return s.site_id == null && s.area_id == null;
        case 'site': return s.site_id === scope.siteId;
        case 'area': return s.area_id === scope.areaId;
    }
}

export default SynopticsPage;
