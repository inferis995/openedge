import { Fragment, useEffect, useMemo, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { ChevronDown, ChevronRight, LayoutTemplate, Pencil, Pin, PinOff, Plus, Trash2 } from '@/components/icons';
import { synopticsApi, Synoptic } from '@/api/synoptics';
import { sitesApi } from '@/api/sites';
import { areasApi } from '@/api/areas';
import { Site, Area } from '@/types';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Card } from '@/components/ui/card';
import { NativeSelect } from '@/components/ui/native-select';
import { RowActions } from '@/components/table/RowActions';
import {
    Dialog, DialogContent, DialogHeader, DialogTitle, DialogFooter,
} from '@/components/ui/dialog';
import {
    Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select';
import { cn } from '@/lib/utils';
import { SynopticWidgetView } from '@/components/synoptics/SynopticWidget';
import { PLANT_BACKGROUND, plantScreen } from '@/components/synoptics/plantColors';
import { currentWidget } from '@/components/synoptics/widgetCatalog';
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

function TreeRow({ label, depth = 0, active, count, expandable, isExpanded, onToggle, onClick }: {
    label: string; depth?: number; active: boolean; count: number;
    expandable?: boolean; isExpanded?: boolean;
    onToggle?: () => void; onClick: () => void;
}) {
    const { t } = useTranslation();
    return (
        <li className={cn('flex items-center border-l-2 text-sm', active ? 'border-primary bg-accent font-medium' : 'border-transparent hover:bg-accent/60')}
            style={{ paddingLeft: depth * 16 }}>
            {expandable ? (
                <button type="button" onClick={onToggle} aria-expanded={isExpanded} aria-label={t('synopticsPage.toggle_areas', { name: label })}
                    className="flex size-8 shrink-0 items-center justify-center text-muted-foreground hover:text-foreground">
                    {isExpanded ? <ChevronDown size={16} /> : <ChevronRight size={16} />}
                </button>
            ) : <span className="w-8 shrink-0" />}
            <button type="button" onClick={onClick} aria-current={active || undefined} className="flex min-w-0 flex-1 items-center gap-2 py-1.5 pr-3 text-left">
                <span className="truncate flex-1">{label}</span>
                {count > 0 && <span className="text-xs font-normal text-muted-foreground">{count}</span>}
            </button>
        </li>
    );
}

/** The drawing at the width of its tile, with sample values. */
function SynopticThumb({ s }: { s: Synoptic }) {
    const box = useRef<HTMLDivElement>(null);
    const [scale, setScale] = useState(0);
    useEffect(() => {
        const el = box.current;
        if (!el) return;
        const measure = () => setScale(Math.min(el.clientWidth / s.canvas_w, el.clientHeight / s.canvas_h));
        measure();
        window.addEventListener('resize', measure);
        return () => window.removeEventListener('resize', measure);
    }, [s.canvas_w, s.canvas_h]);
    return (
        <div ref={box} aria-hidden inert className={cn('flex aspect-video w-full items-center justify-center overflow-hidden', plantScreen(s.background_color))} style={{ background: s.background_color }}>
            <div className="relative shrink-0" style={{ width: s.canvas_w * scale, height: s.canvas_h * scale }}>
                <div className="absolute left-0 top-0 origin-top-left" style={{ width: s.canvas_w, height: s.canvas_h, transform: `scale(${scale})` }}>
                    {scale > 0 && (s.layout || []).map(currentWidget).map(wdg => (
                        <div key={wdg.id} className="absolute" style={{ left: wdg.x, top: wdg.y, width: wdg.w, height: wdg.h, transform: wdg.rotation ? `rotate(${wdg.rotation}deg)` : undefined }}>
                            <SynopticWidgetView widget={wdg} />
                        </div>
                    ))}
                </div>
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

    const handleDelete = async (id: number) => {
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

    const placeOf = (s: Synoptic): string =>
        [sites.find(x => x.id === s.site_id)?.name, areas.find(a => a.id === s.area_id)?.name].filter(Boolean).join(', ') || t('synopticsPage.general_long');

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

            <div className="grid grid-cols-1 gap-4 lg:grid-cols-[15rem_1fr] lg:gap-6">
                {/* Where: a tree on a desk, a list to pick from on a phone. */}
                <NativeSelect className="lg:hidden" aria-label={t('synopticsPage.where')} value={scopeKey(scope)}
                    onChange={(e) => setScope(scopeFromKey(e.target.value, areas))}>
                    <option value="all">{t('synopticsPage.all')}</option>
                    {sites.map(site => (
                        <optgroup key={site.id} label={site.name}>
                            <option value={`site-${site.id}`}>{site.name}</option>
                            {(areasBySite.get(site.id) || []).map(area => <option key={area.id} value={`area-${area.id}`}>{area.name}</option>)}
                        </optgroup>
                    ))}
                    <option value="general">{t('synopticsPage.general_long')}</option>
                </NativeSelect>
                <nav aria-label={t('synopticsPage.where')} className="hidden h-fit rounded-md border bg-card py-1 lg:block">
                    <ul>
                        <TreeRow label={t('synopticsPage.all')} active={scope.kind === 'all'} count={items.length} onClick={() => setScope({ kind: 'all' })} />
                        {sites.map(site => {
                            const siteAreas = areasBySite.get(site.id) || [];
                            const key = `site-${site.id}`;
                            const isExp = expanded.has(key);
                            return (
                                <Fragment key={site.id}>
                                    <TreeRow label={site.name}
                                        active={scope.kind === 'site' && scope.siteId === site.id}
                                        count={countFor({ kind: 'site', siteId: site.id })}
                                        expandable={siteAreas.length > 0} isExpanded={isExp}
                                        onToggle={() => toggle(key)}
                                        onClick={() => setScope({ kind: 'site', siteId: site.id })} />
                                    {isExp && siteAreas.map(area => (
                                        <TreeRow key={area.id} label={area.name} depth={1}
                                            active={scope.kind === 'area' && scope.areaId === area.id}
                                            count={countFor({ kind: 'area', siteId: site.id, areaId: area.id })}
                                            onClick={() => setScope({ kind: 'area', siteId: site.id, areaId: area.id })} />
                                    ))}
                                </Fragment>
                            );
                        })}
                        <TreeRow label={t('synopticsPage.general')} active={scope.kind === 'general'} count={countFor({ kind: 'general' })} onClick={() => setScope({ kind: 'general' })} />
                    </ul>
                </nav>

                <section className="space-y-3">
                    <h2 className="flex items-baseline gap-2 text-lg font-semibold max-lg:sr-only">
                        {scopeTitle()}
                        <span className="text-sm font-normal text-muted-foreground">{t('synopticsPage.page_count', { count: visibleItems.length })}</span>
                    </h2>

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
                        <ul className="grid grid-cols-1 gap-4 sm:grid-cols-2 2xl:grid-cols-3">
                            {visibleItems.map(s => {
                                const pinned = pinnedIds.includes(s.id);
                                return (
                                    <li key={s.id} className="relative flex flex-col overflow-hidden rounded-md border bg-card transition-colors focus-within:border-primary hover:border-primary">
                                        <SynopticThumb s={s} />
                                        <div className="flex items-start gap-1 border-t p-3 pr-2">
                                            <div className="min-w-0 flex-1">
                                                {/* The whole tile opens the drawing; the menu stays above the link. */}
                                                <Link to={`/synoptics/${s.id}`} className="font-semibold after:absolute after:inset-0">{s.name}</Link>
                                                <p className="truncate text-sm text-muted-foreground">{s.description || placeOf(s)}</p>
                                            </div>
                                            <div className="relative z-10 flex shrink-0 items-center">
                                                <Button variant="ghost" size="icon" aria-pressed={pinned} aria-label={t(pinned ? 'synopticEditor.unpin' : 'synopticEditor.pin')}
                                                    title={t(pinned ? 'synopticEditor.unpin' : 'synopticEditor.pin')} onClick={() => togglePin(s.id)}>
                                                    {pinned ? <PinOff size={16} className="text-primary" /> : <Pin size={16} />}
                                                </Button>
                                                {isAdmin() && (
                                                    <RowActions label={s.name} actions={[
                                                        { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: () => navigate(`/synoptics/${s.id}/edit`) },
                                                        { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, onSelect: () => void handleDelete(s.id) },
                                                    ]} />
                                                )}
                                            </div>
                                        </div>
                                    </li>
                                );
                            })}
                        </ul>
                    )}
                </section>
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
                        <fieldset className="grid gap-2">
                            <legend className="mb-2 text-sm font-medium">{t('synopticTemplates.pick')}</legend>
                            <div className="divide-y rounded-sm border">
                                {SYNOPTIC_TEMPLATES.map((id) => (
                                    <label key={id} className={cn('flex cursor-pointer items-start gap-3 px-3 py-2', template === id ? 'bg-accent' : 'hover:bg-accent/60')}>
                                        <input type="radio" name="syn-template" className="mt-1" checked={template === id} onChange={() => setTemplate(id)} />
                                        <span>
                                            <span className="block font-medium">{t(`synopticTemplates.${id}`)}</span>
                                            <span className="block text-sm text-muted-foreground">{t(`synopticTemplates.${id}_desc`)}</span>
                                        </span>
                                    </label>
                                ))}
                            </div>
                            {template !== 'blank' && <p className="text-sm text-muted-foreground">{t('synopticTemplates.after')}</p>}
                        </fieldset>
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                            <div className="grid gap-2">
                                <Label>{t('common.site')}</Label>
                                <Select value={formSiteId} onValueChange={(v) => { setFormSiteId(v); setFormAreaId('none'); }}>
                                    <SelectTrigger><SelectValue placeholder={t('common.site')} /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="none">{t('synopticsPage.none_site')}</SelectItem>
                                        {sites.map(s => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </div>
                            <div className="grid gap-2">
                                <Label>{t('synopticsPage.line_area')}</Label>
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
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setIsOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={handleCreate} disabled={creating || !name.trim()}>{t('synopticsPage.create_open')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

const scopeKey = (s: NodeScope): string => s.kind === 'site' ? `site-${s.siteId}` : s.kind === 'area' ? `area-${s.areaId}` : s.kind;

function scopeFromKey(key: string, areas: Area[]): NodeScope {
    const [kind, id] = key.split('-');
    if (kind === 'site') return { kind, siteId: Number(id) };
    if (kind === 'area') {
        const area = areas.find(a => a.id === Number(id));
        if (area) return { kind, siteId: area.site_id, areaId: area.id };
    }
    return key === 'general' ? { kind: 'general' } : { kind: 'all' };
}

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
