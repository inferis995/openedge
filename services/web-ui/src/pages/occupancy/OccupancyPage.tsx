import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Pencil, Plus, Trash2, Users, X } from '@/components/icons';

import { automationApi } from '@/api/automation';
import { energyApi } from '@/api/energy';
import { occupancyApi, type OccSource, type Space } from '@/api/occupancy';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { TagPicker } from '@/components/automation/common';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { since, spaceStatus } from '@/lib/occupancy';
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

function IdSelect({ value, onChange, items, none }: { value: number | null; onChange: (v: number | null) => void; items: { id: number; name: string }[]; none: string }) {
    return (
        <Select value={String(value ?? 0)} onValueChange={(v) => onChange(Number(v) || null)}>
            <SelectTrigger><SelectValue /></SelectTrigger>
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
            <DialogContent className="max-w-3xl max-h-[90vh] overflow-y-auto">
                <DialogHeader><DialogTitle>{s.id ? t('occ.edit_space') : t('occ.new_space')}</DialogTitle><DialogDescription>{t('occ.editor_hint')}</DialogDescription></DialogHeader>
                <div className="grid gap-3">
                    <div className="grid gap-3 sm:grid-cols-3">
                        <div className="grid gap-1"><Label htmlFor="sp-name">{t('occ.name')}</Label><Input id="sp-name" value={s.name} onChange={(e) => set({ name: e.target.value })} /></div>
                        <div className="grid gap-1"><Label>{t('tb.site')}</Label><SiteSelect value={s.site_id} onChange={(v) => set({ site_id: v })} className="w-full" /></div>
                        <div className="grid gap-1"><Label htmlFor="sp-floor">{t('occ.floor')}</Label><Input id="sp-floor" value={s.floor} onChange={(e) => set({ floor: e.target.value })} /></div>
                        <div className="grid gap-1"><Label htmlFor="sp-cap">{t('occ.capacity')}</Label><Input id="sp-cap" type="number" min={0} value={s.capacity} onChange={(e) => set({ capacity: Number(e.target.value) })} /></div>
                        <div className="grid gap-1"><Label htmlFor="sp-on">{t('occ.on_delay')}</Label><Input id="sp-on" type="number" min={0} value={s.on_delay_s} onChange={(e) => set({ on_delay_s: Number(e.target.value) })} /></div>
                        <div className="grid gap-1"><Label htmlFor="sp-off">{t('occ.off_delay')}</Label><Input id="sp-off" type="number" min={0} value={s.off_delay_s} onChange={(e) => set({ off_delay_s: Number(e.target.value) })} /></div>
                    </div>
                    <Label>{t('occ.sources')}</Label>
                    <p className="text-xs text-muted-foreground -mt-2">{t('occ.sources_hint')}</p>
                    {s.sources.map((src, i) => (
                        <div key={i} className="grid gap-2 sm:grid-cols-[11rem_1fr_6rem_auto_auto] items-center">
                            <Select value={src.kind} onValueChange={(v) => setSrc(i, { kind: v as OccSource['kind'] })}>
                                <SelectTrigger aria-label={t('occ.source_kind')}><SelectValue /></SelectTrigger>
                                <SelectContent>{SOURCE_KINDS.map((k) => <SelectItem key={k} value={k}>{t(`occ.src.${k}`)}</SelectItem>)}</SelectContent>
                            </Select>
                            <TagPicker value={src.tag_id || undefined} onChange={(id) => setSrc(i, { tag_id: id })} />
                            <Input aria-label={t('occ.scale')} type="number" step={0.1} min={0} value={src.scale} disabled={src.kind === 'presence'} onChange={(e) => setSrc(i, { scale: Number(e.target.value) })} />
                            <label className="flex items-center gap-1 text-xs"><Switch checked={src.invert} disabled={src.kind !== 'presence'} onCheckedChange={(v) => setSrc(i, { invert: v })} />{t('occ.invert')}</label>
                            <Button type="button" variant="ghost" size="icon" className="h-8 w-8" aria-label={t('common.delete')} onClick={() => set({ sources: s.sources.filter((_, j) => j !== i) })}><X size={16} /></Button>
                        </div>
                    ))}
                    <Button type="button" variant="outline" size="sm" className="w-fit gap-1" onClick={() => set({ sources: [...s.sources, { kind: 'presence', tag_id: 0, invert: false, scale: 1 }] })}><Plus size={16} />{t('occ.add_source')}</Button>
                    <Label className="mt-2">{t('occ.hooks')}</Label>
                    <p className="text-xs text-muted-foreground -mt-2">{t('occ.hooks_hint')}</p>
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="grid gap-1"><Label>{t('occ.scene_occupied')}</Label><IdSelect value={s.scene_occupied_id} onChange={(v) => set({ scene_occupied_id: v })} items={sceneItems} none={t('occ.none')} /></div>
                        <div className="grid gap-1"><Label>{t('occ.scene_vacant')}</Label><IdSelect value={s.scene_vacant_id} onChange={(v) => set({ scene_vacant_id: v })} items={sceneItems} none={t('occ.none')} /></div>
                        <div className="grid gap-1"><Label>{t('occ.schedule')}</Label><IdSelect value={s.schedule_id} onChange={(v) => set({ schedule_id: v })} items={(schedules.data ?? []).map((x) => ({ id: x.id, name: x.name }))} none={t('occ.none')} /></div>
                        <div className="grid gap-1"><Label htmlFor="sp-ov">{t('occ.override_value')}</Label><Input id="sp-ov" disabled={!s.schedule_id} placeholder="22, true" value={override} onChange={(e) => setOverride(e.target.value)} /></div>
                        <div className="grid gap-1"><Label>{t('occ.energy_meter')}</Label><IdSelect value={s.energy_meter_id} onChange={(v) => set({ energy_meter_id: v })} items={(meters.data ?? []).map((x) => ({ id: x.id, name: x.name }))} none={t('occ.none')} /></div>
                        <div className="grid gap-1"><Label htmlFor="sp-und">{t('occ.underused_pct')}</Label><Input id="sp-und" type="number" min={1} max={100} value={s.underused_pct} onChange={(e) => set({ underused_pct: Number(e.target.value) })} /></div>
                    </div>
                    <label className="flex items-center gap-2 text-sm"><Switch checked={s.enabled} onCheckedChange={(v) => set({ enabled: v })} />{t('occ.enabled')}</label>
                </div>
                <DialogFooter>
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

export default function OccupancyPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [site, setSite] = useState(0);
    const [editing, setEditing] = useState<Space | null>(null);
    const spaces = useQuery({ queryKey: ['occupancy-spaces', selectedOrgId, site], queryFn: () => occupancyApi.spaces(site || undefined), enabled: !!selectedOrgId, refetchInterval: 10_000 });
    const events = useQuery({ queryKey: ['occupancy-events', selectedOrgId], queryFn: () => occupancyApi.events(), enabled: !!selectedOrgId, refetchInterval: 15_000 });
    const del = useMutation({ mutationFn: (id: number) => occupancyApi.deleteSpace(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['occupancy-spaces'] }), onError: (e) => showApiError(e) });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('tb.pick_org')}</p>;
    const rows = spaces.data ?? [];
    return (
        <div className="space-y-4">
            <PageHeader title={t('occ.title')} icon={Users} description={t('occ.hint')}
                actions={<div className="flex gap-2"><SiteSelect value={site} onChange={setSite} allowAll />
                    {isAdmin && <Button className="gap-1" onClick={() => setEditing(emptySpace(site))}><Plus size={16} />{t('occ.new_space')}</Button>}</div>} />
            <QueryState isLoading={spaces.isLoading} error={spaces.error} onRetry={() => void spaces.refetch()} skeleton="cards">
                {rows.length === 0 ? <EmptyState icon={Users} title={t('occ.no_spaces')} description={t('occ.no_spaces_hint')} /> : (
                    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                        {rows.map((s) => {
                            const st = spaceStatus(s.state);
                            const ago = since(s.state?.since);
                            return (
                                <Card key={s.id}>
                                    <CardHeader className="pb-2">
                                        <CardTitle className="text-base flex items-center gap-2">
                                            {s.name}
                                            <StatusBadge tone={TONE[st]} className="ml-auto">{t(`occ.state.${st}`)}</StatusBadge>
                                        </CardTitle>
                                    </CardHeader>
                                    <CardContent className="text-sm space-y-1">
                                        <p className="text-2xl font-semibold tabular-nums">{s.state?.count ?? 0}<span className="text-sm text-muted-foreground font-normal">{s.capacity ? ` / ${s.capacity}` : ''} {t('occ.people')}</span></p>
                                        {s.state && <p className="text-xs text-muted-foreground">{t('occ.since', { n: ago.n, unit: t(`occ.unit_${ago.unit}`) })}{s.state.booked ? ` · ${t('occ.booked_now')}` : ''}</p>}
                                        <p className="text-xs text-muted-foreground">{s.sources.map((x) => `${t(`occ.src.${x.kind}`)}: ${x.alias || x.tag_id}`).join(' · ') || t('occ.bookings_only')}</p>
                                        {isAdmin && <div className="flex justify-end gap-1">
                                            <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.edit')} onClick={() => setEditing(s)}><Pencil size={16} /></Button>
                                            <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.delete')} onClick={async () => {
                                                if (s.id && await confirmAction({ title: t('occ.delete_space', { name: s.name }), destructive: true })) del.mutate(s.id);
                                            }}><Trash2 size={16} /></Button>
                                        </div>}
                                    </CardContent>
                                </Card>
                            );
                        })}
                    </div>
                )}
            </QueryState>
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('occ.events')}</CardTitle></CardHeader>
                <CardContent>
                    <Table>
                        <TableHeader><TableRow><TableHead>{t('occ.when')}</TableHead><TableHead>{t('occ.space')}</TableHead><TableHead>{t('occ.change')}</TableHead><TableHead>{t('occ.automation')}</TableHead></TableRow></TableHeader>
                        <TableBody>
                            {(events.data ?? []).slice(0, 50).map((e) => (
                                <TableRow key={e.id}>
                                    <TableCell className="text-xs">{new Date(e.at).toLocaleString(i18n.language)}</TableCell>
                                    <TableCell className="text-xs">{e.space}</TableCell>
                                    <TableCell><StatusBadge tone={e.occupied ? 'good' : 'neutral'}>{t(e.occupied ? 'occ.state.occupied' : 'occ.state.vacant')}</StatusBadge></TableCell>
                                    <TableCell className="text-xs">{e.detail}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
            {editing && <SpaceEditor initial={editing} onClose={() => setEditing(null)} />}
        </div>
    );
}
