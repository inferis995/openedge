import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Pencil, Plus, Send, Settings2, Trash2, X, Zap } from '@/components/icons';

import { specialSystemsApi, type Camera, type Command, type Point, type SpecialSystem, type StateRule } from '@/api/specialSystems';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { TagPicker } from '@/components/automation/common';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { POINT_STATES, SYSTEM_KINDS, stateTone } from '@/lib/specialSystems';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Configuration of the special systems (docs/modules/SPECIAL_SYSTEMS.md):
// systems with their event mapping and state rules, points from tags or
// events, cameras of the VMS, and the panel commands an administrator may
// enable (audited, through the platform's write path).

const POINT_KINDS = ['zone', 'detector', 'device', 'panel', 'door', 'reader', 'camera', 'lift', 'lamp', 'partition'];

function RulesEditor({ rules, onChange }: { rules: StateRule[]; onChange: (r: StateRule[]) => void }) {
    const { t } = useTranslation();
    const set = (i: number, p: Partial<StateRule>) => onChange(rules.map((r, j) => (j === i ? { ...r, ...p } : r)));
    return (
        <div className="grid gap-2">
            <Label>{t('ss.state_rules')}</Label>
            <p className="text-xs text-muted-foreground -mt-1">{t('ss.state_rules_hint')}</p>
            {rules.map((r, i) => (
                <div key={i} className="grid grid-cols-[1fr_10rem_1fr_auto] gap-2 items-center">
                    <Input aria-label={t('ss.match')} placeholder="2, ALARM, bit:3, *" value={r.match} onChange={(e) => set(i, { match: e.target.value })} />
                    <Select value={r.state} onValueChange={(v) => set(i, { state: v as StateRule['state'] })}>
                        <SelectTrigger aria-label={t('ss.state')}><SelectValue /></SelectTrigger>
                        <SelectContent>{POINT_STATES.map((s) => <SelectItem key={s} value={s}>{t(`ss.state_${s}`)}</SelectItem>)}</SelectContent>
                    </Select>
                    <Input aria-label={t('ss.text')} placeholder={t('ss.text')} value={r.text ?? ''} onChange={(e) => set(i, { text: e.target.value })} />
                    <Button type="button" variant="ghost" size="icon" className="h-8 w-8" aria-label={t('common.delete')} onClick={() => onChange(rules.filter((_, j) => j !== i))}><X size={16} /></Button>
                </div>
            ))}
            <Button type="button" variant="outline" size="sm" className="w-fit gap-1" onClick={() => onChange([...rules, { match: '', state: 'alarm' }])}><Plus size={16} />{t('ss.add_rule')}</Button>
        </div>
    );
}

const emptySystem = (site: number): SpecialSystem => ({
    site_id: site, kind: 'fire', name: '', vendor: '', model: '', notes: '', ingest_key: '', auto_create: false, commands_enabled: false,
    commands: [], enabled: true, mapping: { point_path: '', state_path: '', text_path: '', time_path: '', state_map: [] },
});

function SystemEditor({ initial, onClose }: { initial: SpecialSystem; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [s, setS] = useState<SpecialSystem>(initial);
    const set = (p: Partial<SpecialSystem>) => setS({ ...s, ...p });
    const setMap = (p: Partial<SpecialSystem['mapping']>) => set({ mapping: { ...s.mapping, ...p } });
    const setCmd = (i: number, p: Partial<Command>) => set({ commands: s.commands.map((c, j) => (j === i ? { ...c, ...p } : c)) });
    const save = useMutation({
        mutationFn: () => specialSystemsApi.saveSystem(s),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['special-systems'] }); showApiSuccess(t('ss.saved')); onClose(); },
        onError: (e) => showApiError(e),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-3xl max-h-[90vh] overflow-y-auto">
                <DialogHeader><DialogTitle>{s.id ? t('ss.edit_system') : t('ss.new_system')}</DialogTitle><DialogDescription>{t('ss.system_hint')}</DialogDescription></DialogHeader>
                <div className="grid gap-3">
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="grid gap-1"><Label htmlFor="ss-name">{t('ss.name')}</Label><Input id="ss-name" value={s.name} onChange={(e) => set({ name: e.target.value })} /></div>
                        <div className="grid gap-1"><Label>{t('ss.kind_label')}</Label>
                            <Select value={s.kind} onValueChange={(v) => set({ kind: v as SpecialSystem['kind'] })}>
                                <SelectTrigger><SelectValue /></SelectTrigger>
                                <SelectContent>{SYSTEM_KINDS.map((k) => <SelectItem key={k} value={k}>{t(`ss.kind.${k}`)}</SelectItem>)}</SelectContent>
                            </Select></div>
                        <div className="grid gap-1"><Label>{t('tb.site')}</Label><SiteSelect value={s.site_id} onChange={(v) => set({ site_id: v })} className="w-full" /></div>
                        <div className="grid gap-1"><Label htmlFor="ss-vendor">{t('ss.vendor')}</Label><Input id="ss-vendor" value={s.vendor} onChange={(e) => set({ vendor: e.target.value })} /></div>
                    </div>
                    <Label className="mt-2">{t('ss.mapping')}</Label>
                    <p className="text-xs text-muted-foreground -mt-2">{t('ss.mapping_hint')}</p>
                    <div className="grid gap-2 sm:grid-cols-2">
                        <Input aria-label={t('ss.ingest_key')} placeholder={t('ss.ingest_key')} value={s.ingest_key} onChange={(e) => set({ ingest_key: e.target.value })} />
                        <Input aria-label="point_path" placeholder="point_path (zone.id)" value={s.mapping.point_path} onChange={(e) => setMap({ point_path: e.target.value })} />
                        <Input aria-label="state_path" placeholder="state_path (event.state)" value={s.mapping.state_path} onChange={(e) => setMap({ state_path: e.target.value })} />
                        <Input aria-label="text_path" placeholder="text_path" value={s.mapping.text_path ?? ''} onChange={(e) => setMap({ text_path: e.target.value })} />
                        <Input aria-label="time_path" placeholder="time_path" value={s.mapping.time_path ?? ''} onChange={(e) => setMap({ time_path: e.target.value })} />
                    </div>
                    <label className="flex items-center gap-2 text-sm"><Switch checked={s.auto_create} onCheckedChange={(v) => set({ auto_create: v })} />{t('ss.auto_create')}</label>
                    <RulesEditor rules={s.mapping.state_map} onChange={(r) => setMap({ state_map: r })} />
                    <label className="flex items-center gap-2 text-sm"><Switch checked={s.enabled} onCheckedChange={(v) => set({ enabled: v })} />{t('ss.enabled')}</label>
                    <div className="rounded-md border border-status-warning/40 p-3 grid gap-2">
                        <label className="flex items-center gap-2 text-sm font-medium"><Switch checked={s.commands_enabled} onCheckedChange={(v) => set({ commands_enabled: v })} />{t('ss.commands_enabled')}</label>
                        <p className="text-xs text-muted-foreground">{t('ss.commands_hint')}</p>
                        {s.commands.map((c, i) => (
                            <div key={i} className="grid grid-cols-[8rem_1fr_1fr_6rem_auto] gap-2 items-center">
                                <Input aria-label={t('ss.cmd_key')} placeholder="reset" value={c.key} onChange={(e) => setCmd(i, { key: e.target.value })} />
                                <Input aria-label={t('ss.cmd_label')} placeholder={t('ss.cmd_label')} value={c.label} onChange={(e) => setCmd(i, { label: e.target.value })} />
                                <TagPicker value={c.tag_id || undefined} onChange={(id) => setCmd(i, { tag_id: id })} />
                                <Input aria-label={t('ss.cmd_value')} value={JSON.stringify(c.value ?? 1)} onChange={(e) => {
                                    try { setCmd(i, { value: JSON.parse(e.target.value) }); } catch { /* typing */ }
                                }} />
                                <Button type="button" variant="ghost" size="icon" className="h-8 w-8" aria-label={t('common.delete')} onClick={() => set({ commands: s.commands.filter((_, j) => j !== i) })}><X size={16} /></Button>
                            </div>
                        ))}
                        <Button type="button" variant="outline" size="sm" className="w-fit gap-1" onClick={() => set({ commands: [...s.commands, { key: '', label: '', tag_id: 0, value: 1 }] })}><Plus size={16} />{t('ss.add_command')}</Button>
                    </div>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!s.name.trim() || !s.site_id || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function PointEditor({ initial, cameras, onClose }: { initial: Point; cameras: Camera[]; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [p, setP] = useState<Point>(initial);
    const set = (x: Partial<Point>) => setP({ ...p, ...x });
    const save = useMutation({
        mutationFn: () => specialSystemsApi.savePoint(p),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['special-system'] }); showApiSuccess(t('ss.saved')); onClose(); },
        onError: (e) => showApiError(e),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl max-h-[90vh] overflow-y-auto">
                <DialogHeader><DialogTitle>{p.id ? t('ss.edit_point') : t('ss.new_point')}</DialogTitle><DialogDescription>{t('ss.point_hint')}</DialogDescription></DialogHeader>
                <div className="grid gap-3 sm:grid-cols-2">
                    <div className="grid gap-1"><Label htmlFor="pt-name">{t('ss.name')}</Label><Input id="pt-name" value={p.name} onChange={(e) => set({ name: e.target.value })} /></div>
                    <div className="grid gap-1"><Label htmlFor="pt-code">{t('ss.code')}</Label><Input id="pt-code" value={p.code} onChange={(e) => set({ code: e.target.value })} /></div>
                    <div className="grid gap-1"><Label>{t('ss.point_kind')}</Label>
                        <Select value={p.kind} onValueChange={(v) => set({ kind: v })}>
                            <SelectTrigger><SelectValue /></SelectTrigger>
                            <SelectContent>{POINT_KINDS.map((k) => <SelectItem key={k} value={k}>{t(`ss.pkind.${k}`)}</SelectItem>)}</SelectContent>
                        </Select></div>
                    <div className="grid gap-1"><Label htmlFor="pt-loc">{t('ss.location')}</Label><Input id="pt-loc" value={p.location} onChange={(e) => set({ location: e.target.value })} /></div>
                    <div className="grid gap-1"><Label>{t('ss.state_tag')}</Label><TagPicker value={p.tag_id ?? undefined} onChange={(id) => set({ tag_id: id })} />
                        {p.tag_id && <Button variant="link" size="sm" className="px-0 w-fit" onClick={() => set({ tag_id: null })}>{t('ss.no_tag')}</Button>}</div>
                    <div className="grid gap-1"><Label>{t('ss.camera')}</Label>
                        <Select value={String(p.camera_id ?? 0)} onValueChange={(v) => set({ camera_id: Number(v) || null })}>
                            <SelectTrigger><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="0">{t('ss.no_camera')}</SelectItem>
                                {cameras.map((c) => <SelectItem key={c.id} value={String(c.id)}>{c.name}</SelectItem>)}
                            </SelectContent>
                        </Select></div>
                </div>
                <RulesEditor rules={p.state_map} onChange={(r) => set({ state_map: r })} />
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!(p.name.trim() || p.code.trim()) || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function SystemDetail({ id, isAdmin, cameras, onEdit }: { id: number; isAdmin: boolean; cameras: Camera[]; onEdit: (s: SpecialSystem) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const q = useQuery({ queryKey: ['special-system', id], queryFn: () => specialSystemsApi.system(id), refetchInterval: 10_000 });
    const [point, setPoint] = useState<Point | null>(null);
    const [doc, setDoc] = useState('');
    const push = useMutation({
        mutationFn: () => specialSystemsApi.pushEvents(id, JSON.parse(doc)),
        onSuccess: (r) => { qc.invalidateQueries({ queryKey: ['special-system', id] }); showApiSuccess(JSON.stringify(r)); },
        onError: (e) => showApiError(e),
    });
    const command = useMutation({ mutationFn: (key: string) => specialSystemsApi.command(id, key), onSuccess: () => showApiSuccess(t('ss.command_sent')), onError: (e) => showApiError(e) });
    const delPoint = useMutation({ mutationFn: (pid: number) => specialSystemsApi.deletePoint(pid), onSuccess: () => qc.invalidateQueries({ queryKey: ['special-system', id] }), onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: () => specialSystemsApi.deleteSystem(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['special-systems'] }), onError: (e) => showApiError(e) });
    if (!q.data) return null;
    const { system: s, points } = q.data;
    return (
        <Card>
            <CardHeader className="pb-2">
                <CardTitle className="text-base flex flex-wrap items-center gap-2">
                    {s.name} <span className="text-xs text-muted-foreground font-normal">{t(`ss.kind.${s.kind}`)}{s.ingest_key && ` · ${t('ss.ingest_key')}: ${s.ingest_key}`}</span>
                    {s.commands_enabled && <StatusBadge tone="warning">{t('ss.commands_on')}</StatusBadge>}
                    {isAdmin && <span className="ml-auto flex gap-1">
                        <Button size="sm" variant="outline" className="gap-1" onClick={() => setPoint({ system_id: id, kind: 'zone', code: '', name: '', location: '', tag_id: null, state_map: [], camera_id: null })}><Plus size={16} />{t('ss.new_point')}</Button>
                        <Button size="icon" variant="ghost" className="h-8 w-8" aria-label={t('common.edit')} onClick={() => onEdit(s)}><Pencil size={16} /></Button>
                        <Button size="icon" variant="ghost" className="h-8 w-8" aria-label={t('common.delete')} onClick={async () => {
                            if (await confirmAction({ title: t('ss.delete_system', { name: s.name }), destructive: true })) del.mutate();
                        }}><Trash2 size={16} /></Button>
                    </span>}
                </CardTitle>
            </CardHeader>
            <CardContent className="space-y-3">
                <Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('ss.code')}</TableHead><TableHead>{t('ss.point')}</TableHead><TableHead>{t('ss.source')}</TableHead>
                        <TableHead>{t('ss.state')}</TableHead><TableHead>{t('ss.raw')}</TableHead><TableHead />
                    </TableRow></TableHeader>
                    <TableBody>
                        {points.map((p) => (
                            <TableRow key={p.id}>
                                <TableCell className="font-mono text-xs">{p.code}</TableCell>
                                <TableCell className="text-sm">{p.name}<span className="block text-xs text-muted-foreground">{t(`ss.pkind.${p.kind}`)} {p.location}</span></TableCell>
                                <TableCell className="text-xs">{p.tag_id ? `tag ${p.tag_id}` : t('ss.events_source')}</TableCell>
                                <TableCell><StatusBadge tone={stateTone(p.state)}>{t(`ss.state_${p.state ?? 'unknown'}`)}</StatusBadge></TableCell>
                                <TableCell className="font-mono text-xs">{p.last_value}</TableCell>
                                <TableCell className="text-right">{isAdmin && <>
                                    <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.edit')} onClick={() => setPoint(p)}><Pencil size={16} /></Button>
                                    <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.delete')} onClick={async () => {
                                        if (p.id && await confirmAction({ title: t('ss.delete_point', { name: p.name }), destructive: true })) delPoint.mutate(p.id);
                                    }}><Trash2 size={16} /></Button></>}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
                {isAdmin && s.commands_enabled && s.commands.length > 0 && (
                    <div className="flex flex-wrap items-center gap-2">
                        <span className="text-xs text-muted-foreground">{t('ss.commands')}:</span>
                        {s.commands.map((c) => (
                            <Button key={c.key} size="sm" variant="destructive" className="gap-1" disabled={command.isPending} onClick={async () => {
                                if (await confirmAction({ title: t('ss.confirm_command', { label: c.label || c.key, name: s.name }), description: t('ss.command_warning'), destructive: true })) command.mutate(c.key);
                            }}><Zap size={16} />{c.label || c.key}</Button>
                        ))}
                    </div>
                )}
                {isAdmin && (
                    <div className="grid gap-1">
                        <Label htmlFor={`doc-${id}`}>{t('ss.try_mapping')}</Label>
                        <Textarea id={`doc-${id}`} rows={3} className="font-mono text-xs" placeholder='{"zone": "Z1", "state": "ALARM"}' value={doc} onChange={(e) => setDoc(e.target.value)} />
                        <Button size="sm" variant="outline" className="w-fit gap-1" disabled={!doc.trim() || push.isPending} onClick={() => {
                            try { JSON.parse(doc); push.mutate(); } catch { showApiError(new Error(t('ss.bad_json'))); }
                        }}><Send size={16} />{t('ss.push')}</Button>
                    </div>
                )}
            </CardContent>
            {point && <PointEditor initial={point} cameras={cameras} onClose={() => setPoint(null)} />}
        </Card>
    );
}

function CamerasCard({ cameras, isAdmin, site }: { cameras: Camera[]; isAdmin: boolean; site: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [c, setC] = useState<Camera | null>(null);
    const save = useMutation({ mutationFn: () => specialSystemsApi.saveCamera(c as Camera), onSuccess: () => { qc.invalidateQueries({ queryKey: ['special-cameras'] }); setC(null); }, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: (id: number) => specialSystemsApi.deleteCamera(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['special-cameras'] }), onError: (e) => showApiError(e) });
    return (
        <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base flex items-center gap-2">{t('ss.cameras')}
                {isAdmin && <Button size="sm" variant="outline" className="ml-auto gap-1" onClick={() => setC({ site_id: site, name: '', snapshot_url: '', stream_url: '', vms_url: '', notes: '' })}><Plus size={16} />{t('ss.new_camera')}</Button>}
            </CardTitle></CardHeader>
            <CardContent>
                <p className="text-xs text-muted-foreground mb-2">{t('ss.cameras_hint')}</p>
                <Table>
                    <TableBody>
                        {cameras.map((cam) => (
                            <TableRow key={cam.id}>
                                <TableCell className="text-sm">{cam.name}</TableCell>
                                <TableCell className="text-xs break-all">{cam.vms_url || cam.snapshot_url}</TableCell>
                                <TableCell className="text-right">{isAdmin && <>
                                    <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.edit')} onClick={() => setC(cam)}><Pencil size={16} /></Button>
                                    <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.delete')} onClick={() => cam.id && del.mutate(cam.id)}><Trash2 size={16} /></Button></>}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </CardContent>
            {c && (
                <Dialog open onOpenChange={(o) => !o && setC(null)}>
                    <DialogContent className="max-w-lg">
                        <DialogHeader><DialogTitle>{c.id ? t('ss.edit_camera') : t('ss.new_camera')}</DialogTitle><DialogDescription>{t('ss.cameras_hint')}</DialogDescription></DialogHeader>
                        <div className="grid gap-2">
                            <Input aria-label={t('ss.name')} placeholder={t('ss.name')} value={c.name} onChange={(e) => setC({ ...c, name: e.target.value })} />
                            <SiteSelect value={c.site_id} onChange={(v) => setC({ ...c, site_id: v })} className="w-full" />
                            <Input aria-label="snapshot_url" placeholder={t('ss.snapshot_url')} value={c.snapshot_url} onChange={(e) => setC({ ...c, snapshot_url: e.target.value })} />
                            <Input aria-label="stream_url" placeholder={t('ss.stream_url')} value={c.stream_url} onChange={(e) => setC({ ...c, stream_url: e.target.value })} />
                            <Input aria-label="vms_url" placeholder={t('ss.vms_url')} value={c.vms_url} onChange={(e) => setC({ ...c, vms_url: e.target.value })} />
                        </div>
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setC(null)}>{t('common.cancel')}</Button>
                            <Button disabled={!c.name.trim() || !c.site_id || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </Card>
    );
}

export default function SpecialSystemsConfigPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [site, setSite] = useState(0);
    const [editing, setEditing] = useState<SpecialSystem | null>(null);
    const systems = useQuery({ queryKey: ['special-systems', selectedOrgId, site], queryFn: () => specialSystemsApi.systems(site || undefined), enabled: !!selectedOrgId });
    const cameras = useQuery({ queryKey: ['special-cameras', selectedOrgId], queryFn: () => specialSystemsApi.cameras(), enabled: !!selectedOrgId });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('tb.pick_org')}</p>;
    return (
        <div className="space-y-4">
            <PageHeader title={t('ss.config_title')} icon={Settings2} description={t('ss.config_hint')}
                breadcrumbs={[{ label: t('ss.title'), to: '/special-systems' }, { label: t('ss.config_title') }]}
                actions={<div className="flex gap-2"><SiteSelect value={site} onChange={setSite} allowAll />
                    {isAdmin && <Button className="gap-1" onClick={() => setEditing(emptySystem(site))}><Plus size={16} />{t('ss.new_system')}</Button>}</div>} />
            <p className="text-xs text-muted-foreground">{t('ss.disclaimer')}</p>
            <QueryState isLoading={systems.isLoading} error={systems.error} onRetry={() => void systems.refetch()} skeleton="cards">
                <div className="grid gap-3">
                    {(systems.data ?? []).map((s) => s.id && <SystemDetail key={s.id} id={s.id} isAdmin={isAdmin} cameras={cameras.data ?? []} onEdit={setEditing} />)}
                </div>
            </QueryState>
            <CamerasCard cameras={cameras.data ?? []} isAdmin={isAdmin} site={site} />
            {editing && <SystemEditor initial={editing} onClose={() => setEditing(null)} />}
        </div>
    );
}
