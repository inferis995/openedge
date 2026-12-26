import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { DoorOpen, Plus, X } from '@/components/icons';

import { automationApi } from '@/api/automation';
import { energyApi } from '@/api/energy';
import { occupancyApi, type OccSource, type Space } from '@/api/occupancy';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { DataTablePagination } from '@/components/ui/data-table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RowActions } from '@/components/table/RowActions';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { TagPicker } from '@/components/automation/common';
import { PickOrg } from '@/components/buildings/common';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { MissingNote } from '@/components/sequences/common';
import { usePagination } from '@/hooks/useDataTable';
import { livePoll } from '@/lib/livePoll';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtWhen } from '@/lib/mesFormat';
import { since, spaceStatus } from '@/lib/occupancy';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Space occupancy (docs/modules/OCCUPANCY.md): each space's live state from
// its counters, presence points and bookings, the scene or program it
// drives, the log of its changes.

const SOURCE_KINDS: OccSource['kind'][] = ['people_counter', 'presence', 'access_count', 'wifi_count'];
const TONE = { occupied: 'good', vacant: 'neutral', booked: 'info', stale: 'warning', unknown: 'neutral' } as const;

const emptySpace = (site: number): Space => ({
    site_id: site, name: '', floor: '', capacity: 0, area_m2: 0, on_delay_s: 60, off_delay_s: 900, count_mode: 'max', sources: [],
    scene_occupied_id: null, scene_vacant_id: null, schedule_id: null, override_max_min: 720, energy_meter_id: null, underused_pct: 30,
    enabled: true, notes: '',
});

function IdSelect({ value, onChange, items, none, label }: { value: number | null; onChange: (v: number | null) => void; items: { id: number; name: string }[]; none: string; label: string }) {
    return (
        <Select value={String(value ?? 0)} onValueChange={(v) => onChange(Number(v) || null)}>
            <SelectTrigger aria-label={label}><SelectValue /></SelectTrigger>
            <SelectContent>
                <SelectItem value="0">{none}</SelectItem>
                {items.map((x) => <SelectItem key={x.id} value={String(x.id)}>{x.name}</SelectItem>)}
            </SelectContent>
        </Select>
    );
}

function SpaceEditor({ initial, onClose }: { initial: Space; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [s, setS] = useState<Space>(initial);
    const set = (p: Partial<Space>) => setS({ ...s, ...p });
    const setSrc = (i: number, p: Partial<OccSource>) => set({ sources: s.sources.map((x, j) => (j === i ? { ...x, ...p } : x)) });
    const scenes = useQuery({ queryKey: ['automation-scenes', 'pick'], queryFn: automationApi.scenes, retry: false });
    const schedules = useQuery({ queryKey: ['automation-schedules', 'pick'], queryFn: automationApi.schedules, retry: false });
    const meters = useQuery({ queryKey: ['energy-meters', 'pick'], queryFn: energyApi.meters, retry: false });
    const [override, setOverride] = useState(s.override_value === undefined || s.override_value === null ? '' : JSON.stringify(s.override_value));
    const save = useMutation({
        mutationFn: () => {
            let ov: unknown;
            if (s.schedule_id && override.trim() !== '') ov = JSON.parse(override);
            return occupancyApi.saveSpace({ ...s, override_value: ov });
        },
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['occupancy-spaces'] }); showApiSuccess(t('occ.saved')); onClose(); },
        onError: (e) => showApiError(e),
    });
    const sceneItems = (scenes.data ?? []).map((x) => ({ id: x.id, name: x.name }));
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-3xl">
                <DialogHeader><DialogTitle>{s.id ? t('occ.edit_space') : t('occ.new_space')}</DialogTitle><DialogDescription>{t('occ.editor_hint')}</DialogDescription></DialogHeader>
                <div className="grid gap-5">
                    <div className="grid gap-x-4 gap-y-3 sm:grid-cols-3">
                        <Field label={t('occ.name')} htmlFor="sp-name"><Input id="sp-name" value={s.name} onChange={(e) => set({ name: e.target.value })} /></Field>
                        <Field label={t('tb.site')}><SiteSelect value={s.site_id} onChange={(v) => set({ site_id: v })} className="w-full" /></Field>
                        <div className="grid grid-cols-2 gap-4">
                            <Field label={t('occ.floor')} htmlFor="sp-floor"><Input id="sp-floor" value={s.floor} onChange={(e) => set({ floor: e.target.value })} /></Field>
                            <Field label={t('occ.capacity')} htmlFor="sp-cap"><Input id="sp-cap" type="number" min={0} value={s.capacity} onChange={(e) => set({ capacity: Number(e.target.value) })} /></Field>
                        </div>
                    </div>
                    <section className="grid gap-3 border-t pt-4">
                        <div className="flex items-start justify-between gap-4">
                            <div>
                                <h3 className="font-semibold">{t('occ.sources')}</h3>
                                <p className="text-sm text-muted-foreground">{t('occ.sources_hint')}</p>
                            </div>
                            <Button type="button" variant="outline" size="sm" className="shrink-0" onClick={() => set({ sources: [...s.sources, { kind: 'presence', tag_id: 0, invert: false, scale: 1 }] })}><Plus size={16} aria-hidden />{t('occ.add_source')}</Button>
                        </div>
                        {s.sources.map((src, i) => (
                            <div key={i} className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 max-sm:border-b max-sm:pb-3 sm:grid-cols-[11rem_minmax(0,1fr)_9rem_auto]">
                                <Select value={src.kind} onValueChange={(v) => setSrc(i, { kind: v as OccSource['kind'] })}>
                                    <SelectTrigger aria-label={t('occ.source_kind')} className="max-sm:col-span-2"><SelectValue /></SelectTrigger>
                                    <SelectContent>{SOURCE_KINDS.map((k) => <SelectItem key={k} value={k}>{t(`occ.src.${k}`)}</SelectItem>)}</SelectContent>
                                </Select>
                                <div className="min-w-0 max-sm:col-span-2"><TagPicker value={src.tag_id || undefined} onChange={(id) => setSrc(i, { tag_id: id })} /></div>
                                {/* A presence is yes or no and may be wired the other way round; a count is multiplied. */}
                                {src.kind === 'presence'
                                    ? <label className="flex min-h-9 items-center gap-2 text-sm"><Switch checked={src.invert} onCheckedChange={(v) => setSrc(i, { invert: v })} />{t('occ.invert')}</label>
                                    : <label className="flex items-center gap-2 text-sm">{t('occ.scale')}<Input aria-label={t('occ.scale')} type="number" step={0.1} min={0} className="min-w-0 max-sm:w-24" value={src.scale} onChange={(e) => setSrc(i, { scale: Number(e.target.value) })} /></label>}
                                <IconButton icon={X} label={t('common.delete')} onClick={() => set({ sources: s.sources.filter((_, j) => j !== i) })} />
                            </div>
                        ))}
                        <div className="grid grid-cols-2 gap-4 sm:max-w-md">
                            <Field label={t('occ.on_delay')} htmlFor="sp-on"><Input id="sp-on" type="number" min={0} value={s.on_delay_s} onChange={(e) => set({ on_delay_s: Number(e.target.value) })} /></Field>
                            <Field label={t('occ.off_delay')} htmlFor="sp-off"><Input id="sp-off" type="number" min={0} value={s.off_delay_s} onChange={(e) => set({ off_delay_s: Number(e.target.value) })} /></Field>
                        </div>
                    </section>
                    <section className="grid gap-x-4 gap-y-3 border-t pt-4 sm:grid-cols-2">
                        <div className="sm:col-span-2">
                            <h3 className="font-semibold">{t('occ.hooks')}</h3>
                            <p className="text-sm text-muted-foreground">{t('occ.hooks_hint')}</p>
                        </div>
                        <Field label={t('occ.scene_occupied')}><IdSelect label={t('occ.scene_occupied')} value={s.scene_occupied_id} onChange={(v) => set({ scene_occupied_id: v })} items={sceneItems} none={t('occ.none')} /></Field>
                        <Field label={t('occ.scene_vacant')}><IdSelect label={t('occ.scene_vacant')} value={s.scene_vacant_id} onChange={(v) => set({ scene_vacant_id: v })} items={sceneItems} none={t('occ.none')} /></Field>
                        <Field label={t('occ.schedule')}><IdSelect label={t('occ.schedule')} value={s.schedule_id} onChange={(v) => set({ schedule_id: v })} items={(schedules.data ?? []).map((x) => ({ id: x.id, name: x.name }))} none={t('occ.none')} /></Field>
                        <Field label={t('occ.override_value')} htmlFor="sp-ov" hint={t('occ.override_hint')}><Input id="sp-ov" disabled={!s.schedule_id} placeholder="22, true" value={override} onChange={(e) => setOverride(e.target.value)} /></Field>
                    </section>
                    <section className="grid gap-x-4 gap-y-3 border-t pt-4 sm:grid-cols-2">
                        <h3 className="font-semibold sm:col-span-2">{t('occ.analysis')}</h3>
                        <Field label={t('occ.energy_meter')}><IdSelect label={t('occ.energy_meter')} value={s.energy_meter_id} onChange={(v) => set({ energy_meter_id: v })} items={(meters.data ?? []).map((x) => ({ id: x.id, name: x.name }))} none={t('occ.none')} /></Field>
                        <Field label={t('occ.underused_pct')} htmlFor="sp-und" className="max-w-52"><Input id="sp-und" type="number" min={1} max={100} value={s.underused_pct} onChange={(e) => set({ underused_pct: Number(e.target.value) })} /></Field>
                    </section>
                    <label className="flex items-center gap-3 border-t pt-4 text-sm"><Switch checked={s.enabled} onCheckedChange={(v) => set({ enabled: v })} />{t('occ.enabled')}</label>
                </div>
                <DialogFooter>
                    <MissingNote fields={[!s.name.trim() && t('occ.name'), !s.site_id && t('tb.site'), s.sources.some((x) => !x.tag_id) && t('occ.source_tag')]} />
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!s.name.trim() || !s.site_id || save.isPending || s.sources.some((x) => !x.tag_id)} onClick={() => {
                        if (s.schedule_id && override.trim() !== '') {
                            try { JSON.parse(override); } catch { showApiError(new Error(t('occ.bad_value'))); return; }
                        }
                        save.mutate();
                    }}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** The server says "no automation" in its own words; the rest is what was done (a scene, an override). */
const automationText = (detail: string) => (detail === 'no automation' ? '' : detail);

export default function OccupancyPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [site, setSite] = useState(0);
    const [editing, setEditing] = useState<Space | null>(null);
    const spaces = useQuery({ queryKey: ['occupancy-spaces', selectedOrgId, site], queryFn: () => occupancyApi.spaces(site || undefined), enabled: !!selectedOrgId, refetchInterval: livePoll(10_000) });
    const events = useQuery({ queryKey: ['occupancy-events', selectedOrgId], queryFn: () => occupancyApi.events(), enabled: !!selectedOrgId, refetchInterval: livePoll(15_000) });
    const del = useMutation({ mutationFn: (id: number) => occupancyApi.deleteSpace(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['occupancy-spaces'] }), onError: (e) => showApiError(e) });
    const pager = usePagination(events.data ?? [], 10);
    if (!selectedOrgId) return <PickOrg title={t('occ.title')} />;
    const rows = spaces.data ?? [];
    const live = rows.filter((s) => s.enabled);
    const people = live.reduce((n, s) => n + (s.state?.count ?? 0), 0);
    const seats = live.reduce((n, s) => n + s.capacity, 0);
    const inUse = live.filter((s) => s.state?.occupied).length;
    const booked = live.filter((s) => s.state?.booked && !s.state.occupied).length;
    const stale = live.filter((s) => s.state?.stale).length;
    const add = isAdmin && <Button onClick={() => setEditing(emptySpace(site))}><Plus size={16} aria-hidden />{t('occ.new_space')}</Button>;
    return (
        <div className="space-y-6">
            <PageHeader title={t('occ.title')} description={t('occ.hint')}
                secondaryActions={rows.length > 0 && <Button variant="outline" asChild><Link to="/occupancy/analytics">{t('occ.analytics_title')}</Link></Button>}
                actions={rows.length > 0 ? add : undefined} />
            <QueryState isLoading={spaces.isLoading} error={spaces.error} onRetry={() => void spaces.refetch()}>
                {(rows.length > 0 || site > 0) && <Toolbar><SiteSelect value={site} onChange={setSite} allowAll className="w-full sm:w-52" /></Toolbar>}
                {rows.length === 0 ? <Card><EmptyState icon={DoorOpen} title={t('occ.no_spaces')} description={t('occ.no_spaces_hint')} action={add || undefined} /></Card> : (
                    <>
                        <KpiGrid className="lg:grid-cols-4 xl:grid-cols-4">
                            <KpiTile label={t('occ.kpi_people')} value={people} unit={seats ? t('occ.of', { n: seats }) : undefined} />
                            <KpiTile label={t('occ.kpi_occupied')} value={inUse} unit={t('occ.of', { n: live.length })} />
                            <KpiTile label={t('occ.kpi_booked')} value={booked} help={t('occ.kpi_booked_help')} />
                            <KpiTile label={t('occ.kpi_stale')} value={stale} tone={stale ? 'warning' : undefined} />
                        </KpiGrid>
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('occ.space')}</TableHead><TableHead>{t('occ.change')}</TableHead><TableHead>{t('occ.people')}</TableHead><TableHead>{t('occ.sources')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow></TableHeader>
                                <TableBody>
                                    {rows.map((s) => {
                                        const st = spaceStatus(s.state);
                                        const ago = since(s.state?.since);
                                        const count = s.state?.count ?? 0;
                                        // Presence sensors say that somebody is in, not how many.
                                        const uncounted = !!s.state?.occupied && count === 0 && !s.sources.some((x) => x.kind !== 'presence');
                                        const full = s.capacity > 0 && count > s.capacity;
                                        return (
                                            <TableRow key={s.id}>
                                                <TableCell><div>
                                                    <span className={cn('font-medium', !s.enabled && 'text-muted-foreground')}>{s.name}</span>
                                                    {s.floor && <span className="block text-xs text-muted-foreground">{t('occ.floor_n', { floor: s.floor })}</span>}
                                                </div></TableCell>
                                                <TableCell>{!s.enabled ? <span className="text-muted-foreground">{t('occ.off')}</span> : (
                                                    <div>
                                                        <span className="flex flex-wrap items-center gap-2">
                                                            <StatusBadge tone={TONE[st]}>{t(`occ.state.${st}`)}</StatusBadge>
                                                            {st !== 'booked' && s.state?.booked && <Badge variant="outline">{t('occ.booked_now')}</Badge>}
                                                        </span>
                                                        {s.state && <span className="block text-xs text-muted-foreground">{t('occ.since', { n: ago.n, unit: t(`occ.unit_${ago.unit}`) })}</span>}
                                                    </div>
                                                )}</TableCell>
                                                <TableCell>
                                                    {uncounted ? <span className="text-muted-foreground">{t('occ.uncounted')}</span> : <div className="w-36">
                                                        <span className={cn('text-base font-semibold', full && 'text-status-warning')}>{count}</span>
                                                        {s.capacity > 0 && <span className="text-muted-foreground"> {t('occ.of', { n: s.capacity })}</span>}
                                                        {s.capacity > 0 && <RangeBar value={count} max={s.capacity} tone={full ? 'warning' : 'neutral'} className="mt-1 h-1.5" />}
                                                    </div>}
                                                </TableCell>
                                                <TableCell className="text-muted-foreground">
                                                    {s.sources.length === 0 ? t('occ.bookings_only') : (
                                                        <div>{s.sources.map((x, i) => <span key={i} className="block">{t(`occ.src.${x.kind}`)}: {x.alias || t('auto.tag_n', { id: x.tag_id })}</span>)}</div>
                                                    )}
                                                </TableCell>
                                                <TableCell className="text-right">{isAdmin && <RowActions label={s.name} actions={[
                                                    { id: 'edit', label: t('common.edit'), onSelect: () => setEditing(s) },
                                                    { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void (async () => {
                                                        if (s.id && await confirmAction({ title: t('occ.delete_space', { name: s.name }), destructive: true })) del.mutate(s.id);
                                                    })() },
                                                ]} />}</TableCell>
                                            </TableRow>
                                        );
                                    })}
                                </TableBody>
                            </Table>
                        </div>
                        <Section title={t('occ.events')}>
                            <QueryState isLoading={events.isLoading} error={events.error} onRetry={() => void events.refetch()}>
                                {pager.total === 0 ? <Card className="px-4 py-3 text-sm text-muted-foreground">{t('occ.no_events')}</Card> : (
                                    <div className="overflow-hidden rounded-lg border bg-card">
                                        <Table>
                                            <TableHeader><TableRow><TableHead>{t('occ.when')}</TableHead><TableHead>{t('occ.space')}</TableHead><TableHead>{t('occ.change')}</TableHead><TableHead className="text-right">{t('occ.people')}</TableHead><TableHead>{t('occ.automation')}</TableHead></TableRow></TableHeader>
                                            <TableBody>
                                                {pager.visible.map((e) => (
                                                    <TableRow key={e.id}>
                                                        <TableCell className="whitespace-nowrap">{fmtWhen(e.at)}</TableCell>
                                                        <TableCell className="font-medium">{e.space}</TableCell>
                                                        <TableCell><StatusBadge tone={e.occupied ? 'good' : 'neutral'}>{t(e.occupied ? 'occ.state.occupied' : 'occ.state.vacant')}</StatusBadge></TableCell>
                                                        {/* A sensor of presence says that somebody is there, not how many. */}
                                                        <TableCell className="text-right">{e.occupied && !e.count ? <span className="text-muted-foreground">–</span> : e.count}</TableCell>
                                                        <TableCell className="text-muted-foreground">{automationText(e.detail) || '–'}</TableCell>
                                                    </TableRow>
                                                ))}
                                            </TableBody>
                                        </Table>
                                    </div>
                                )}
                                <DataTablePagination {...pager} />
                            </QueryState>
                        </Section>
                    </>
                )}
            </QueryState>
            {editing && <SpaceEditor initial={editing} onClose={() => setEditing(null)} />}
        </div>
    );
}
