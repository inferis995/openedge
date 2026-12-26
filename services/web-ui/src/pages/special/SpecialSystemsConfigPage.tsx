import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Camera as CameraIcon, Plus, ShieldAlert, X } from '@/components/icons';

import { specialSystemsApi, type Camera, type Command, type Point, type SpecialSystem, type StateRule } from '@/api/specialSystems';
import { TagPicker } from '@/components/automation/common';
import { useOrgTags } from '@/components/automation/useOrgTags';
import { ListDetail, PickOrg } from '@/components/buildings/common';
import { Choice, Group } from '@/components/buildings/form';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { useOrgSites } from '@/components/buildings/useOrgSites';
import { MissingNote } from '@/components/sequences/common';
import { RowActions } from '@/components/table/RowActions';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton, QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Textarea } from '@/components/ui/textarea';
import { formatApiError, showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { livePoll } from '@/lib/livePoll';
import { POINT_STATES, SYSTEM_KINDS, safeLink } from '@/lib/specialSystems';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { panelTone } from './panelTone';

// Configuration of the special systems (docs/modules/SPECIAL_SYSTEMS.md):
// systems with their event mapping and state rules, points from tags or
// events, the cameras' links, and the commands only an administrator can
// enable (audited, through the platform's write path).

const POINT_KINDS = ['zone', 'detector', 'device', 'panel', 'door', 'reader', 'camera', 'lift', 'lamp', 'partition'];
const INGEST_PATH = '/api/special-systems/ingest/';

function RulesEditor({ rules, onChange }: { rules: StateRule[]; onChange: (r: StateRule[]) => void }) {
    const { t } = useTranslation();
    const set = (i: number, p: Partial<StateRule>) => onChange(rules.map((r, j) => (j === i ? { ...r, ...p } : r)));
    return (
        <div className="grid gap-3 sm:col-span-2">
            {rules.map((r, i) => (
                <div key={i} className="grid grid-cols-2 items-center gap-2 max-sm:border-b max-sm:pb-3 sm:grid-cols-[minmax(0,1fr)_10rem_minmax(0,1fr)_auto]">
                    <Input aria-label={t('ss.match')} placeholder={t('ss.match')} value={r.match} onChange={(e) => set(i, { match: e.target.value })} />
                    <Choice label={t('ss.state')} value={r.state} onChange={(v) => set(i, { state: v as StateRule['state'] })}
                        items={POINT_STATES.map((s) => ({ value: s, label: t(`ss.state_${s}`) }))} />
                    <Input aria-label={t('ss.text')} placeholder={t('ss.text')} value={r.text ?? ''} onChange={(e) => set(i, { text: e.target.value })} />
                    <IconButton icon={X} label={t('common.delete')} onClick={() => onChange(rules.filter((_, j) => j !== i))} />
                </div>
            ))}
            <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => onChange([...rules, { match: '', state: 'alarm' }])}><Plus size={16} aria-hidden />{t('ss.add_rule')}</Button>
        </div>
    );
}

function Toggle({ checked, onChange, label, hint }: { checked: boolean; onChange: (v: boolean) => void; label: string; hint?: string }) {
    return (
        <div className="sm:col-span-2">
            <label className="flex w-fit items-center gap-3 text-sm font-medium"><Switch checked={checked} onCheckedChange={onChange} />{label}</label>
            {hint && <p className="mt-1 text-xs text-muted-foreground">{hint}</p>}
        </div>
    );
}

const emptySystem = (site: number): SpecialSystem => ({
    site_id: site, kind: 'fire', name: '', vendor: '', model: '', notes: '', ingest_key: '', auto_create: false, commands_enabled: false,
    commands: [], enabled: true, mapping: { point_path: '', state_path: '', text_path: '', time_path: '', state_map: [] },
});

// The server refuses a rule or a command that is not complete.
const ruleMissing = (rules: StateRule[]) => rules.some((r) => !r.match.trim());

// A command's value is JSON; a bare word is a text. What is being typed is
// kept as typed ("-" and "1." are on the way to a number) and read on saving.
type DraftCommand = Command & { typed: string };

function readValue(s: string): unknown {
    if (!s.trim()) return 1;
    try { return JSON.parse(s); } catch { return s; }
}
const showValue = (v: unknown) => (typeof v === 'string' && readValue(v) === v ? v : JSON.stringify(v ?? 1));

function SystemEditor({ initial, onClose }: { initial: SpecialSystem; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [s, setS] = useState<SpecialSystem>(initial);
    const [cmds, setCmds] = useState<DraftCommand[]>(() => initial.commands.map((c) => ({ ...c, typed: showValue(c.value) })));
    const set = (p: Partial<SpecialSystem>) => setS({ ...s, ...p });
    const setMap = (p: Partial<SpecialSystem['mapping']>) => set({ mapping: { ...s.mapping, ...p } });
    const setCmd = (i: number, p: Partial<DraftCommand>) => setCmds(cmds.map((c, j) => (j === i ? { ...c, ...p } : c)));
    const save = useMutation({
        mutationFn: () => specialSystemsApi.saveSystem({ ...s, commands: cmds.map(({ typed, ...c }) => ({ ...c, value: readValue(typed) })) }),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['special-systems'] });
            if (s.id) qc.invalidateQueries({ queryKey: ['special-system', s.id] });
            showApiSuccess(t('ss.saved')); onClose();
        },
        onError: (e) => showApiError(e),
    });
    const missing = [
        !s.name.trim() && t('ss.name'), !s.site_id && t('ss.site'), ruleMissing(s.mapping.state_map) && t('ss.match'),
        cmds.some((c) => !c.key.trim()) && t('ss.cmd_code'), cmds.some((c) => !c.tag_id) && t('ss.cmd_tag'),
    ];
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader><DialogTitle>{s.id ? t('ss.edit_system') : t('ss.new_system')}</DialogTitle><DialogDescription>{t('ss.system_hint')}</DialogDescription></DialogHeader>
                <div className="grid gap-5">
                    <Group title={t('ss.group_system')}>
                        <Field label={t('ss.name')} htmlFor="ss-name"><Input id="ss-name" value={s.name} onChange={(e) => set({ name: e.target.value })} /></Field>
                        <Field label={t('ss.kind_label')} htmlFor="ss-kind">
                            <Choice id="ss-kind" label={t('ss.kind_label')} value={s.kind} onChange={(v) => set({ kind: v as SpecialSystem['kind'] })}
                                items={SYSTEM_KINDS.map((k) => ({ value: k, label: t(`ss.kind.${k}`) }))} />
                        </Field>
                        <Field label={t('ss.site')}><SiteSelect value={s.site_id} onChange={(v) => set({ site_id: v })} className="w-full" /></Field>
                        <Field label={t('ss.vendor')} htmlFor="ss-vendor" optional><Input id="ss-vendor" value={s.vendor} onChange={(e) => set({ vendor: e.target.value })} /></Field>
                        <Toggle checked={s.enabled} onChange={(v) => set({ enabled: v })} label={t('ss.enabled')} hint={t('ss.enabled_hint')} />
                    </Group>
                    <Group title={t('ss.state_rules')} hint={t('ss.state_rules_hint')}>
                        <RulesEditor rules={s.mapping.state_map} onChange={(r) => setMap({ state_map: r })} />
                    </Group>
                    <Group title={t('ss.mapping')} hint={t('ss.mapping_hint')}>
                        <Field className="sm:col-span-2" label={t('ss.ingest_key')} htmlFor="ss-key" optional hint={<span className="break-all">{t('ss.ingest_address')} <span className="font-mono">{INGEST_PATH}{s.ingest_key || t('ss.ingest_key_here')}</span></span>}>
                            <Input id="ss-key" className="font-mono" value={s.ingest_key} onChange={(e) => set({ ingest_key: e.target.value })} />
                        </Field>
                        <Field label={t('ss.path_point')} htmlFor="ss-p1"><Input id="ss-p1" className="font-mono" placeholder="zone.id" value={s.mapping.point_path} onChange={(e) => setMap({ point_path: e.target.value })} /></Field>
                        <Field label={t('ss.path_state')} htmlFor="ss-p2"><Input id="ss-p2" className="font-mono" placeholder="event.state" value={s.mapping.state_path} onChange={(e) => setMap({ state_path: e.target.value })} /></Field>
                        <Field label={t('ss.path_text')} htmlFor="ss-p3" optional><Input id="ss-p3" className="font-mono" placeholder="event.text" value={s.mapping.text_path ?? ''} onChange={(e) => setMap({ text_path: e.target.value })} /></Field>
                        <Field label={t('ss.path_time')} htmlFor="ss-p4" optional><Input id="ss-p4" className="font-mono" placeholder="event.time" value={s.mapping.time_path ?? ''} onChange={(e) => setMap({ time_path: e.target.value })} /></Field>
                        <Toggle checked={s.auto_create} onChange={(v) => set({ auto_create: v })} label={t('ss.auto_create')} hint={t('ss.auto_create_hint')} />
                    </Group>
                    <Group title={t('ss.commands')} hint={t('ss.commands_hint')}>
                        <Toggle checked={s.commands_enabled} onChange={(v) => set({ commands_enabled: v })} label={t('ss.commands_enabled')} />
                        {cmds.map((c, i) => (
                            <div key={i} className="grid gap-x-4 gap-y-3 border-t pt-3 sm:col-span-2 sm:grid-cols-2">
                                <Field label={t('ss.cmd_label')} htmlFor={`ss-cl-${i}`} action={(
                                    <button type="button" className="text-xs font-medium text-primary hover:underline sm:hidden" onClick={() => setCmds(cmds.filter((_, j) => j !== i))}>{t('ss.remove')}</button>
                                )}><Input id={`ss-cl-${i}`} value={c.label} onChange={(e) => setCmd(i, { label: e.target.value })} /></Field>
                                <Field label={t('ss.cmd_key')} htmlFor={`ss-ck-${i}`} action={(
                                    <button type="button" className="text-xs font-medium text-primary hover:underline max-sm:hidden" onClick={() => setCmds(cmds.filter((_, j) => j !== i))}>{t('ss.remove')}</button>
                                )}><Input id={`ss-ck-${i}`} className="font-mono" placeholder="reset" value={c.key} onChange={(e) => setCmd(i, { key: e.target.value })} /></Field>
                                <Field label={t('ss.cmd_tag')}><TagPicker label={t('ss.cmd_tag')} value={c.tag_id || undefined} onChange={(id) => setCmd(i, { tag_id: id })} /></Field>
                                <Field label={t('ss.cmd_value')} htmlFor={`ss-cv-${i}`}><Input id={`ss-cv-${i}`} className="font-mono" value={c.typed} onChange={(e) => setCmd(i, { typed: e.target.value })} /></Field>
                            </div>
                        ))}
                        <Button type="button" variant="outline" size="sm" className="w-fit sm:col-span-2" onClick={() => setCmds([...cmds, { key: '', label: '', tag_id: 0, value: 1, typed: '1' }])}><Plus size={16} aria-hidden />{t('ss.add_command')}</Button>
                    </Group>
                </div>
                <DialogFooter>
                    <MissingNote fields={missing} />
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={missing.some(Boolean) || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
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
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['special-system'] }); qc.invalidateQueries({ queryKey: ['special-systems'] });
            showApiSuccess(t('ss.saved')); onClose();
        },
        onError: (e) => showApiError(e),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader><DialogTitle>{p.id ? t('ss.edit_point') : t('ss.new_point')}</DialogTitle><DialogDescription>{t('ss.point_hint')}</DialogDescription></DialogHeader>
                <div className="grid gap-5">
                    <Group title={t('ss.point')}>
                        <Field label={t('ss.name')} htmlFor="pt-name"><Input id="pt-name" value={p.name} onChange={(e) => set({ name: e.target.value })} /></Field>
                        <Field label={t('ss.code')} htmlFor="pt-code"><Input id="pt-code" className="font-mono" value={p.code} onChange={(e) => set({ code: e.target.value })} /></Field>
                        <Field label={t('ss.point_kind')} htmlFor="pt-kind">
                            <Choice id="pt-kind" label={t('ss.point_kind')} value={p.kind} onChange={(v) => set({ kind: v })} items={POINT_KINDS.map((k) => ({ value: k, label: t(`ss.pkind.${k}`) }))} />
                        </Field>
                        <Field label={t('ss.location')} htmlFor="pt-loc" optional><Input id="pt-loc" value={p.location} onChange={(e) => set({ location: e.target.value })} /></Field>
                        <Field label={t('ss.camera')} htmlFor="pt-cam" hint={t('ss.point_camera_hint')}>
                            <Choice id="pt-cam" label={t('ss.camera')} value={String(p.camera_id ?? 0)} onChange={(v) => set({ camera_id: Number(v) || null })}
                                items={[{ value: '0', label: t('ss.no_camera') }, ...cameras.map((c) => ({ value: String(c.id), label: c.name }))]} />
                        </Field>
                    </Group>
                    <Group title={t('ss.group_state')}>
                        <Field className="sm:col-span-2" label={t('ss.state_tag')} optional hint={p.tag_id ? undefined : t('ss.no_tag')}
                            action={p.tag_id ? <button type="button" className="text-xs font-medium text-primary hover:underline" onClick={() => set({ tag_id: null })}>{t('ss.clear_tag')}</button> : undefined}>
                            <TagPicker label={t('ss.state_tag')} value={p.tag_id ?? undefined} onChange={(id) => set({ tag_id: id })} />
                        </Field>
                        <div className="sm:col-span-2">
                            <p className="text-sm font-medium">{t('ss.point_rules')}</p>
                            <p className="mb-2 text-xs text-muted-foreground">{t('ss.point_rules_hint')}</p>
                            <RulesEditor rules={p.state_map} onChange={(r) => set({ state_map: r })} />
                        </div>
                    </Group>
                </div>
                <DialogFooter>
                    <MissingNote fields={[!(p.name.trim() || p.code.trim()) && t('ss.name'), ruleMissing(p.state_map) && t('ss.match')]} />
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!(p.name.trim() || p.code.trim()) || ruleMissing(p.state_map) || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

interface PushResult { events: number; unchanged: number; created: number; unknown?: string[] | null }

/** Sends one event by hand, to see if the fields and the rules are right. */
function TryDialog({ system, onClose }: { system: SpecialSystem; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [doc, setDoc] = useState('');
    const [bad, setBad] = useState('');
    const readable = !!system.mapping.point_path && !!system.mapping.state_path;
    const push = useMutation({
        mutationFn: () => specialSystemsApi.pushEvents(system.id as number, JSON.parse(doc)) as Promise<PushResult>,
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['special-system', system.id] }); qc.invalidateQueries({ queryKey: ['special-systems'] }); },
        onError: (e) => {
            const m = /^event (\d+): (\S+) or (\S+) not found$/.exec(formatApiError(e).message);
            if (m) setBad(t('ss.event_fields', { n: m[1], point: m[2], state: m[3] })); else showApiError(e);
        },
    });
    const r = push.data;
    const unknown = r?.unknown ?? [];
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader><DialogTitle>{t('ss.try_title')}</DialogTitle><DialogDescription>{t('ss.try_hint', { name: system.name })}</DialogDescription></DialogHeader>
                <Field label={t('ss.try_mapping')} htmlFor="ss-doc" error={bad}>
                    <Textarea id="ss-doc" rows={6} className="font-mono" placeholder='{"zone": "Z1", "state": "ALARM"}' value={doc} aria-invalid={!!bad} onChange={(e) => { setDoc(e.target.value); setBad(''); }} />
                </Field>
                {!readable && <Alert variant="warning"><AlertDescription>{t('ss.try_no_mapping')}</AlertDescription></Alert>}
                {r && (
                    <div role="status" className="space-y-1 border-l-4 px-3 py-1 text-sm">
                        <p>{t('ss.push_done', { events: r.events, unchanged: r.unchanged, created: r.created })}</p>
                        {unknown.length > 0 && <p className="text-status-warning">{t('ss.push_unknown')} <span className="font-mono">{unknown.join(', ')}</span></p>}
                    </div>
                )}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.close')}</Button>
                    <Button disabled={!readable || !doc.trim() || push.isPending} onClick={() => {
                        try { JSON.parse(doc); push.mutate(); } catch { setBad(t('ss.bad_json')); }
                    }}>{t('ss.push')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function SystemDetail({ id, isAdmin, cameras, onEdit }: { id: number; isAdmin: boolean; cameras: Camera[]; onEdit: (s: SpecialSystem) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: tags = [] } = useOrgTags();
    const q = useQuery({ queryKey: ['special-system', id], queryFn: () => specialSystemsApi.system(id), refetchInterval: livePoll(10_000) });
    const [point, setPoint] = useState<Point | null>(null);
    const [trying, setTrying] = useState(false);
    const command = useMutation({ mutationFn: (key: string) => specialSystemsApi.command(id, key), onSuccess: () => showApiSuccess(t('ss.command_sent')), onError: (e) => showApiError(e) });
    const delPoint = useMutation({
        mutationFn: (pid: number) => specialSystemsApi.deletePoint(pid),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['special-system', id] }); qc.invalidateQueries({ queryKey: ['special-systems'] }); },
        onError: (e) => showApiError(e),
    });
    const del = useMutation({ mutationFn: () => specialSystemsApi.deleteSystem(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['special-systems'] }), onError: (e) => showApiError(e) });
    if (q.isLoading) return <PageSkeleton variant="table" rows={4} />;
    if (!q.data) return <ErrorState error={q.error} onRetry={() => void q.refetch()} />;
    const { system: s, points } = q.data;
    const newPoint = isAdmin && (
        <Button size="sm" variant="outline" onClick={() => setPoint({ system_id: id, kind: 'zone', code: '', name: '', location: '', tag_id: null, state_map: [], camera_id: null })}><Plus size={16} aria-hidden />{t('ss.new_point')}</Button>
    );
    const tagName = (tid: number) => { const g = tags.find((x) => x.id === tid); return g ? g.alias || g.code : `#${tid}`; };
    return (
        <Card className="overflow-hidden">
            <div className="flex flex-wrap items-start justify-between gap-3 border-b px-4 py-3">
                <div className="min-w-0">
                    <h2 className="text-lg font-semibold leading-tight">{s.name}</h2>
                    <p className="text-sm text-muted-foreground">{t(`ss.kind.${s.kind}`)}</p>
                </div>
                {isAdmin && (
                    <div className="flex items-center gap-2">
                        <Button size="sm" variant="outline" onClick={() => onEdit(s)}>{t('common.edit')}</Button>
                        <MoreActions size="sm" actions={[
                            { id: 'try', label: t('ss.try_title'), onSelect: () => setTrying(true) },
                            { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void (async () => {
                                if (await confirmAction({ title: t('ss.delete_system', { name: s.name }), destructive: true })) del.mutate();
                            })() },
                        ]} />
                    </div>
                )}
            </div>
            <DetailList columns={2} className="border-b px-4 py-2 md:[&>div:nth-last-child(2)]:border-b-0">
                <DetailItem label={t('ss.vendor')}>{s.vendor || '–'}</DetailItem>
                <DetailItem label={t('ss.supervision')}>{s.enabled ? t('ss.on') : t('ss.disabled_system')}</DetailItem>
                <DetailItem label={t('ss.ingest_key')}>{s.ingest_key ? <span className="break-all font-mono">{s.ingest_key}</span> : '–'}</DetailItem>
                <DetailItem label={t('ss.commands')}>{s.commands_enabled ? t('ss.commands_on') : t('ss.commands_off')}</DetailItem>
            </DetailList>
            {isAdmin && s.commands_enabled && s.commands.length > 0 && (
                <div className="space-y-2 border-b px-4 py-3">
                    <h3 className="text-sm font-semibold">{t('ss.commands_send')}</h3>
                    <div className="flex flex-wrap items-center gap-2">
                        {s.commands.map((c) => (
                            <Button key={c.key} size="sm" variant="outline" disabled={command.isPending} onClick={async () => {
                                if (await confirmAction({ title: t('ss.confirm_command', { label: c.label || c.key, name: s.name }), description: t('ss.command_warning'), destructive: true })) command.mutate(c.key);
                            }}>{c.label || c.key}</Button>
                        ))}
                    </div>
                </div>
            )}
            {points.length === 0 ? <EmptyState icon={ShieldAlert} title={t('ss.no_points')} description={t('ss.no_points_hint')} action={newPoint || undefined} /> : (
                <>
                    <div className="flex items-center justify-between gap-3 px-4 pt-3 sm:pb-3">
                        <h3 className="font-semibold">{t('ss.points')}</h3>
                        {newPoint}
                    </div>
                    <div className="max-sm:p-3 sm:border-t">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('ss.point')}</TableHead><TableHead>{t('ss.state')}</TableHead><TableHead>{t('ss.code')}</TableHead>
                                <TableHead>{t('ss.state_from')}</TableHead><TableHead>{t('ss.raw')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {points.map((p) => (
                                    <TableRow key={p.id}>
                                        <TableCell><div><span className="font-medium">{p.name || p.code}</span><span className="block text-xs text-muted-foreground">{[t(`ss.pkind.${p.kind}`, { defaultValue: p.kind }), p.location].filter(Boolean).join(', ')}</span></div></TableCell>
                                        <TableCell><StatusBadge tone={panelTone(p.state)}>{t(`ss.state_${p.state ?? 'unknown'}`)}</StatusBadge></TableCell>
                                        <TableCell><span className="break-all font-mono text-xs">{p.code || '–'}</span></TableCell>
                                        <TableCell className="text-muted-foreground"><span className="break-words">{p.tag_id ? tagName(p.tag_id) : t('ss.events_source')}</span></TableCell>
                                        <TableCell><span className="break-all font-mono text-xs">{p.last_value || '–'}</span></TableCell>
                                        <TableCell className="text-right">{isAdmin && <RowActions label={p.name || p.code} actions={[
                                            { id: 'edit', label: t('common.edit'), onSelect: () => setPoint(p) },
                                            { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void (async () => {
                                                if (p.id && await confirmAction({ title: t('ss.delete_point', { name: p.name || p.code }), destructive: true })) delPoint.mutate(p.id);
                                            })() },
                                        ]} />}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                </>
            )}
            {point && <PointEditor initial={point} cameras={cameras} onClose={() => setPoint(null)} />}
            {trying && <TryDialog system={s} onClose={() => setTrying(false)} />}
        </Card>
    );
}

function SystemsTab({ site, setSite, isAdmin, cameras }: { site: number; setSite: (id: number) => void; isAdmin: boolean; cameras: Camera[] }) {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [editing, setEditing] = useState<SpecialSystem | null>(null);
    const [picked, setPicked] = useState<number | null>(null);
    const systems = useQuery({ queryKey: ['special-systems', selectedOrgId, site], queryFn: () => specialSystemsApi.systems(site || undefined), enabled: !!selectedOrgId });
    const rows = [...(systems.data ?? [])].sort((a, b) => SYSTEM_KINDS.indexOf(a.kind) - SYSTEM_KINDS.indexOf(b.kind) || a.name.localeCompare(b.name));
    const found = rows.find((s) => s.id === picked);
    const shown = found ?? rows[0];
    const add = isAdmin && <Button onClick={() => setEditing(emptySystem(site))}><Plus size={16} aria-hidden />{t('ss.new_system')}</Button>;
    return (
        <div className="space-y-4">
            <Toolbar>
                <SiteSelect value={site} onChange={setSite} allowAll className="w-full sm:w-52" />
                {rows.length > 0 && add && <div className="sm:ml-auto">{add}</div>}
            </Toolbar>
            <QueryState isLoading={systems.isLoading} error={systems.error} onRetry={() => void systems.refetch()}>
                {!shown ? <Card><EmptyState icon={ShieldAlert} title={t('ss.no_systems')} description={t('ss.no_systems_hint')} action={add || undefined} /></Card> : (
                    <ListDetail className="xl:grid-cols-[21rem_minmax(0,1fr)]" picked={found?.id ?? null} onBack={() => setPicked(null)} backLabel={t('ss.all_systems')} list={(
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader><TableRow><TableHead>{t('ss.system')}</TableHead><TableHead className="text-right">{t('ss.points')}</TableHead></TableRow></TableHeader>
                                <TableBody>
                                    {rows.map((s) => (
                                        <TableRow key={s.id} className={cn('cursor-pointer', s.id === shown.id && 'xl:bg-primary/8 xl:hover:bg-primary/8')} onClick={() => setPicked(s.id ?? null)}>
                                            <TableCell>
                                                <button type="button" className="group text-left" aria-pressed={s.id === shown.id} onClick={(e) => { e.stopPropagation(); setPicked(s.id ?? null); }}>
                                                    <span className="font-medium group-hover:underline">{s.name}</span>
                                                    <span className="block text-xs text-muted-foreground">{t(`ss.kind.${s.kind}`)}{!s.enabled && `, ${t('ss.disabled_system').toLowerCase()}`}</span>
                                                </button>
                                            </TableCell>
                                            <TableCell className="text-right tabular-nums">{Object.values(s.counts ?? {}).reduce((a, b) => a + b, 0)}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    )}>
                        {shown.id && <SystemDetail key={shown.id} id={shown.id} isAdmin={isAdmin} cameras={cameras} onEdit={setEditing} />}
                    </ListDetail>
                )}
            </QueryState>
            {editing && <SystemEditor initial={editing} onClose={() => setEditing(null)} />}
        </div>
    );
}

const LINKS = [['vms_url', 'ss.link_vms'], ['snapshot_url', 'ss.link_snapshot'], ['stream_url', 'ss.link_stream']] as const;

function CamerasTab({ site, setSite, isAdmin }: { site: number; setSite: (id: number) => void; isAdmin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const { data: sites = [] } = useOrgSites();
    const q = useQuery({ queryKey: ['special-cameras', selectedOrgId], queryFn: () => specialSystemsApi.cameras(), enabled: !!selectedOrgId });
    const [c, setC] = useState<Camera | null>(null);
    const save = useMutation({
        mutationFn: () => specialSystemsApi.saveCamera(c as Camera),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['special-cameras'] }); showApiSuccess(t('ss.saved')); setC(null); },
        onError: (e) => showApiError(e),
    });
    const del = useMutation({ mutationFn: (id: number) => specialSystemsApi.deleteCamera(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['special-cameras'] }), onError: (e) => showApiError(e) });
    const rows = (q.data ?? []).filter((x) => !site || x.site_id === site);
    const add = isAdmin && <Button onClick={() => setC({ site_id: site, name: '', snapshot_url: '', stream_url: '', vms_url: '', notes: '' })}><Plus size={16} aria-hidden />{t('ss.new_camera')}</Button>;
    return (
        <div className="space-y-4">
            <Toolbar>
                <SiteSelect value={site} onChange={setSite} allowAll className="w-full sm:w-52" />
                {rows.length > 0 && add && <div className="sm:ml-auto">{add}</div>}
            </Toolbar>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {rows.length === 0 ? <Card><EmptyState icon={CameraIcon} title={t('ss.no_cameras')} description={t('ss.cameras_hint')} action={add || undefined} /></Card> : (
                    <div className="overflow-hidden rounded-lg border bg-card">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('ss.camera')}</TableHead><TableHead>{t('ss.site')}</TableHead><TableHead>{t('ss.links')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {rows.map((cam) => (
                                    <TableRow key={cam.id}>
                                        <TableCell className="font-medium">{cam.name}</TableCell>
                                        <TableCell className="text-muted-foreground">{sites.find((x) => x.id === cam.site_id)?.name ?? '–'}</TableCell>
                                        <TableCell>
                                            <span className="flex flex-wrap gap-x-4 gap-y-1 max-sm:justify-end">
                                                {LINKS.filter(([k]) => cam[k]).map(([k, label]) => {
                                                    const href = safeLink(cam[k]);
                                                    return href
                                                        ? <a key={k} href={href} target="_blank" rel="noopener noreferrer" className="font-medium text-primary hover:underline" title={cam[k]}>{t(label)}</a>
                                                        : <span key={k} title={cam[k]}>{t(label)}</span>;
                                                })}
                                                {LINKS.every(([k]) => !cam[k]) && <span className="text-muted-foreground">–</span>}
                                            </span>
                                        </TableCell>
                                        <TableCell className="text-right">{isAdmin && <RowActions label={cam.name} actions={[
                                            { id: 'edit', label: t('common.edit'), onSelect: () => setC(cam) },
                                            { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void (async () => {
                                                if (cam.id && await confirmAction({ title: t('ss.delete_point', { name: cam.name }), destructive: true })) del.mutate(cam.id);
                                            })() },
                                        ]} />}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
            {c && (
                <Dialog open onOpenChange={(o) => !o && setC(null)}>
                    <DialogContent className="max-w-xl">
                        <DialogHeader><DialogTitle>{c.id ? t('ss.edit_camera') : t('ss.new_camera')}</DialogTitle><DialogDescription>{t('ss.cameras_hint')}</DialogDescription></DialogHeader>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field label={t('ss.name')} htmlFor="cam-name"><Input id="cam-name" value={c.name} onChange={(e) => setC({ ...c, name: e.target.value })} /></Field>
                            <Field label={t('ss.site')}><SiteSelect value={c.site_id} onChange={(v) => setC({ ...c, site_id: v })} className="w-full" /></Field>
                            <Field className="sm:col-span-2" label={t('ss.vms_url')} htmlFor="cam-vms" optional><Input id="cam-vms" type="url" className="font-mono" placeholder="https://" value={c.vms_url} onChange={(e) => setC({ ...c, vms_url: e.target.value })} /></Field>
                            <Field className="sm:col-span-2" label={t('ss.snapshot_url')} htmlFor="cam-snap" optional hint={t('ss.snapshot_hint')}><Input id="cam-snap" type="url" className="font-mono" placeholder="https://" value={c.snapshot_url} onChange={(e) => setC({ ...c, snapshot_url: e.target.value })} /></Field>
                            <Field className="sm:col-span-2" label={t('ss.stream_url')} htmlFor="cam-stream" optional hint={t('ss.stream_hint')}><Input id="cam-stream" type="url" className="font-mono" placeholder="rtsp://" value={c.stream_url} onChange={(e) => setC({ ...c, stream_url: e.target.value })} /></Field>
                        </div>
                        <DialogFooter>
                            <MissingNote fields={[!c.name.trim() && t('ss.name'), !c.site_id && t('ss.site')]} />
                            <Button variant="outline" onClick={() => setC(null)}>{t('common.cancel')}</Button>
                            <Button disabled={!c.name.trim() || !c.site_id || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </div>
    );
}

export default function SpecialSystemsConfigPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [site, setSite] = useState(0);
    const cameras = useQuery({ queryKey: ['special-cameras', selectedOrgId], queryFn: () => specialSystemsApi.cameras(), enabled: !!selectedOrgId });
    if (!selectedOrgId) return <PickOrg title={t('ss.config_title')} />;
    return (
        <div className="space-y-6">
            <PageHeader title={t('ss.config_title')} description={t('ss.config_hint')}
                breadcrumbs={[{ label: t('ss.title'), to: '/special-systems' }, { label: t('ss.config_title') }]} />
            <Tabs defaultValue="systems" className="space-y-4">
                <TabsList>
                    <TabsTrigger value="systems">{t('ss.systems')}</TabsTrigger>
                    <TabsTrigger value="cameras">{t('ss.cameras')}</TabsTrigger>
                </TabsList>
                <TabsContent value="systems"><SystemsTab site={site} setSite={setSite} isAdmin={isAdmin} cameras={cameras.data ?? []} /></TabsContent>
                <TabsContent value="cameras"><CamerasTab site={site} setSite={setSite} isAdmin={isAdmin} /></TabsContent>
            </Tabs>
        </div>
    );
}
