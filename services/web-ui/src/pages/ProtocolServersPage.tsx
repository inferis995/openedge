import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { RefreshCw, Save, ShieldAlert, Trash2, Wand2 } from '@/components/icons';
import {
    BACNET_TYPES, COMMANDABLE, duplicates, pointProblem, protocolServersApi,
    type BACnetType, type ExposedPoint, type ProtocolServerSettings, type RequestLog,
} from '@/api/protocolServers';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { MachineSelect } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';

/**
 * Impostazioni › Integrazioni › Server BACnet e OPC UA: OpenEdge as a device
 * other supervisors read (docs/modules/PROTOCOL_SERVERS.md). Off by default;
 * writes off by default even with a server on.
 */
export default function ProtocolServersPage() {
    const { t } = useTranslation();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    return (
        <>
            <SettingsPageHeader title={t('protocolServers.title')} description={t('protocolServers.description')} />
            <Alert className="mb-4">
                <ShieldAlert className="size-4" />
                <AlertDescription>{t('protocolServers.security_note')}</AlertDescription>
            </Alert>
            <Tabs defaultValue="status">
                <TabsList>
                    <TabsTrigger value="status">{t('protocolServers.tab.status')}</TabsTrigger>
                    <TabsTrigger value="settings">{t('protocolServers.tab.settings')}</TabsTrigger>
                    <TabsTrigger value="points">{t('protocolServers.tab.points')}</TabsTrigger>
                    {isAdmin && <TabsTrigger value="users">{t('protocolServers.tab.users')}</TabsTrigger>}
                    {isAdmin && <TabsTrigger value="certificates">{t('protocolServers.tab.certificates')}</TabsTrigger>}
                </TabsList>
                <TabsContent value="status"><StatusTab /></TabsContent>
                <TabsContent value="settings"><SettingsTab readOnly={!isAdmin} /></TabsContent>
                <TabsContent value="points"><PointsTab readOnly={!isAdmin} /></TabsContent>
                {isAdmin && <TabsContent value="users"><UsersTab /></TabsContent>}
                {isAdmin && <TabsContent value="certificates"><CertificatesTab /></TabsContent>}
            </Tabs>
        </>
    );
}

function Recent({ rows }: { rows?: RequestLog[] }) {
    const { t } = useTranslation();
    if (!rows?.length) return <p className="text-sm text-muted-foreground">{t('protocolServers.status.no_requests')}</p>;
    return (
        <Table>
            <TableHeader>
                <TableRow>
                    <TableHead>{t('protocolServers.status.at')}</TableHead>
                    <TableHead>{t('protocolServers.status.from')}</TableHead>
                    <TableHead>{t('protocolServers.status.service')}</TableHead>
                    <TableHead>{t('protocolServers.status.result')}</TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                {[...rows].reverse().slice(0, 20).map((r, i) => (
                    <TableRow key={i}>
                        <TableCell className="whitespace-nowrap text-xs">{new Date(r.at).toLocaleTimeString()}</TableCell>
                        <TableCell className="text-xs">{r.user ? `${r.user} @ ${r.from}` : r.from}</TableCell>
                        <TableCell className="text-xs">{r.service} {r.object ?? r.node ?? ''}</TableCell>
                        <TableCell className="text-xs">
                            <Badge variant={r.result === 'ok' ? 'success' : 'warning'}>{r.result}</Badge>
                        </TableCell>
                    </TableRow>
                ))}
            </TableBody>
        </Table>
    );
}

function RunBadge({ enabled, running, error }: { enabled: boolean; running?: boolean; error?: string }) {
    const { t } = useTranslation();
    if (!enabled) return <Badge variant="muted">{t('protocolServers.status.off')}</Badge>;
    if (running) return <Badge variant="success">{t('protocolServers.status.running')}</Badge>;
    return <Badge variant="alarm" title={error}>{error ? t('protocolServers.status.error') : t('protocolServers.status.not_running')}</Badge>;
}

function StatusTab() {
    const { t } = useTranslation();
    const q = useQuery({ queryKey: ['protocol-servers', 'status'], queryFn: protocolServersApi.status, refetchInterval: 5000 });
    const d = q.data;
    const st = d?.status;
    return (
        <div className="grid gap-4 lg:grid-cols-2">
            {d && !d.reported && (d.bacnet_enabled || d.opcua_enabled) && (
                <Alert className="lg:col-span-2"><AlertDescription>{t('protocolServers.status.not_reported')}</AlertDescription></Alert>
            )}
            <Card>
                <CardHeader>
                    <CardTitle className="flex items-center gap-2">BACnet/IP <RunBadge enabled={!!d?.bacnet_enabled} running={st?.bacnet.running} error={st?.bacnet.error} /></CardTitle>
                    <CardDescription>
                        {st?.bacnet.running
                            ? t('protocolServers.status.bacnet_line', { device: st.bacnet.device, address: st.bacnet.address, objects: st.bacnet.objects })
                            : st?.bacnet.error}
                    </CardDescription>
                </CardHeader>
                <CardContent className="space-y-3 text-sm">
                    {st?.bacnet.stats && (
                        <>
                            <p>{t('protocolServers.status.bacnet_counts', st.bacnet.stats)}</p>
                            <p className="font-medium">{t('protocolServers.status.clients')}</p>
                            <ul className="text-xs text-muted-foreground">
                                {st.bacnet.stats.clients.slice(0, 10).map((c) => (
                                    <li key={c.address}>{c.address} · {c.requests} · {new Date(c.last_seen).toLocaleTimeString()}</li>
                                ))}
                            </ul>
                            <Recent rows={st.bacnet.stats.recent} />
                        </>
                    )}
                </CardContent>
            </Card>
            <Card>
                <CardHeader>
                    <CardTitle className="flex items-center gap-2">OPC UA <RunBadge enabled={!!d?.opcua_enabled} running={st?.opcua.running} error={st?.opcua.error} /></CardTitle>
                    <CardDescription>{st?.opcua.running ? st.opcua.endpoints?.join(' · ') : st?.opcua.error}</CardDescription>
                </CardHeader>
                <CardContent className="space-y-3 text-sm">
                    {st?.opcua.stats && (
                        <>
                            <p>{t('protocolServers.status.opcua_counts', { variables: st.opcua.variables, ...st.opcua.stats })}</p>
                            <p className="font-medium">{t('protocolServers.status.sessions')}</p>
                            <ul className="text-xs text-muted-foreground">
                                {st.opcua.stats.sessions.map((s, i) => (
                                    <li key={i}>{s.user} @ {s.remote} · {s.requests} · {s.can_write ? t('protocolServers.users.can_write') : t('protocolServers.users.read_only')}</li>
                                ))}
                            </ul>
                            <Recent rows={st.opcua.stats.recent} />
                        </>
                    )}
                </CardContent>
            </Card>
            {st && <p className="text-xs text-muted-foreground lg:col-span-2">{t('protocolServers.status.node', { node: st.node, role: st.role })}</p>}
        </div>
    );
}

function Toggle({ id, label, hint, checked, onChange, disabled }: {
    id: string; label: string; hint?: string; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean;
}) {
    return (
        <div className="flex items-start justify-between gap-4">
            <div>
                <Label htmlFor={id}>{label}</Label>
                {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
            </div>
            <Switch id={id} checked={checked} onCheckedChange={onChange} disabled={disabled} />
        </div>
    );
}

function SettingsTab({ readOnly }: { readOnly: boolean }) {
    const q = useQuery({ queryKey: ['protocol-servers', 'settings'], queryFn: protocolServersApi.settings });
    if (!q.data) return null;
    // Keyed on the fetch: a save that refetches starts the form from what was stored.
    return <SettingsForm key={q.dataUpdatedAt} stored={q.data} readOnly={readOnly} />;
}

function SettingsForm({ stored, readOnly }: { stored: ProtocolServerSettings; readOnly: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [s, setS] = useState<ProtocolServerSettings>(stored);
    const set = (patch: Partial<ProtocolServerSettings>) => setS({ ...s, ...patch });
    const save = async () => {
        if ((s.bacnet_writes && !stored.bacnet_writes) || (s.opcua_writes && !stored.opcua_writes)) {
            const ok = await confirmAction({ title: t('protocolServers.settings.writes_confirm_title'),
                description: t('protocolServers.settings.writes_confirm'), confirmLabel: t('protocolServers.settings.enable_writes') });
            if (!ok) return;
        }
        try {
            await protocolServersApi.saveSettings(s);
            await qc.invalidateQueries({ queryKey: ['protocol-servers'] });
            showApiSuccess(t('protocolServers.saved'));
        } catch (e) {
            showApiError(e);
        }
    };
    return (
        <div className="grid gap-4 lg:grid-cols-2">
            <Card>
                <CardHeader>
                    <CardTitle>BACnet/IP</CardTitle>
                    <CardDescription>{t('protocolServers.settings.bacnet_hint')}</CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">
                    <Toggle id="bacnet-on" label={t('protocolServers.settings.enabled')} checked={s.bacnet_enabled}
                        onChange={(v) => set({ bacnet_enabled: v, bacnet_writes: v && s.bacnet_writes })} disabled={readOnly} />
                    <Toggle id="bacnet-writes" label={t('protocolServers.settings.writes')} hint={t('protocolServers.settings.writes_hint')}
                        checked={s.bacnet_writes} onChange={(v) => set({ bacnet_writes: v })} disabled={readOnly || !s.bacnet_enabled} />
                    <div className="grid grid-cols-2 gap-3">
                        <div><Label htmlFor="bacnet-port">{t('protocolServers.settings.udp_port')}</Label>
                            <Input id="bacnet-port" type="number" value={s.bacnet_port} disabled={readOnly}
                                onChange={(e) => set({ bacnet_port: Number(e.target.value) })} /></div>
                        <div><Label htmlFor="bacnet-dev">{t('protocolServers.settings.device_instance')}</Label>
                            <Input id="bacnet-dev" type="number" value={s.bacnet_device_instance} disabled={readOnly}
                                onChange={(e) => set({ bacnet_device_instance: Number(e.target.value) })} /></div>
                        <div><Label htmlFor="bacnet-name">{t('protocolServers.settings.device_name')}</Label>
                            <Input id="bacnet-name" value={s.bacnet_device_name} disabled={readOnly}
                                onChange={(e) => set({ bacnet_device_name: e.target.value })} /></div>
                        <div><Label htmlFor="bacnet-loc">{t('protocolServers.settings.location')}</Label>
                            <Input id="bacnet-loc" value={s.bacnet_location} disabled={readOnly}
                                onChange={(e) => set({ bacnet_location: e.target.value })} /></div>
                    </div>
                </CardContent>
            </Card>
            <Card>
                <CardHeader>
                    <CardTitle>OPC UA</CardTitle>
                    <CardDescription>{t('protocolServers.settings.opcua_hint')}</CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">
                    <Toggle id="opcua-on" label={t('protocolServers.settings.enabled')} checked={s.opcua_enabled}
                        onChange={(v) => set({ opcua_enabled: v, opcua_writes: v && s.opcua_writes })} disabled={readOnly} />
                    <Toggle id="opcua-writes" label={t('protocolServers.settings.writes')} hint={t('protocolServers.settings.writes_hint_opcua')}
                        checked={s.opcua_writes} onChange={(v) => set({ opcua_writes: v })} disabled={readOnly || !s.opcua_enabled} />
                    <Toggle id="opcua-none" label={t('protocolServers.settings.allow_none')} hint={t('protocolServers.settings.allow_none_hint')}
                        checked={s.opcua_allow_none} onChange={(v) => set({ opcua_allow_none: v })} disabled={readOnly} />
                    <Toggle id="opcua-anon" label={t('protocolServers.settings.allow_anonymous')} hint={t('protocolServers.settings.allow_anonymous_hint')}
                        checked={s.opcua_allow_anonymous} onChange={(v) => set({ opcua_allow_anonymous: v })} disabled={readOnly} />
                    <div className="grid grid-cols-2 gap-3">
                        <div><Label htmlFor="opcua-port">{t('protocolServers.settings.tcp_port')}</Label>
                            <Input id="opcua-port" type="number" value={s.opcua_port} disabled={readOnly}
                                onChange={(e) => set({ opcua_port: Number(e.target.value) })} /></div>
                        <div><Label htmlFor="opcua-hosts">{t('protocolServers.settings.hostnames')}</Label>
                            <Input id="opcua-hosts" value={s.opcua_hostnames.join(', ')} disabled={readOnly} placeholder="bms.example.local"
                                onChange={(e) => set({ opcua_hostnames: e.target.value.split(',').map((h) => h.trim()).filter(Boolean) })} /></div>
                    </div>
                </CardContent>
            </Card>
            {!readOnly && (
                <div className="lg:col-span-2">
                    <Button onClick={() => void save()}><Save className="mr-2 size-4" />{t('protocolServers.save')}</Button>
                    {s.updated_by && <span className="ml-3 text-xs text-muted-foreground">{t('protocolServers.settings.updated', { by: s.updated_by })}</span>}
                </div>
            )}
        </div>
    );
}

function PointsTab({ readOnly }: { readOnly: boolean }) {
    const q = useQuery({ queryKey: ['protocol-servers', 'points'], queryFn: protocolServersApi.points });
    if (!q.data) return null;
    return <PointsEditor key={q.dataUpdatedAt} stored={q.data} readOnly={readOnly} refetch={() => void q.refetch()} />;
}

function PointsEditor({ stored, readOnly, refetch }: { stored: ExposedPoint[]; readOnly: boolean; refetch: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [rows, setRows] = useState<ExposedPoint[]>(stored);
    const [fresh, setFresh] = useState<Set<number>>(new Set());
    const [machine, setMachine] = useState<number | ''>('');
    const [filter, setFilter] = useState('');
    const dup = useMemo(() => duplicates(rows), [rows]);
    const shown = rows.filter((r) => !filter || `${r.alias} ${r.bacnet_name} ${r.opcua_path}`.toLowerCase().includes(filter.toLowerCase()));
    const change = (tagId: number, patch: Partial<ExposedPoint>) =>
        setRows((rs) => rs.map((r) => (r.tag_id === tagId ? { ...r, ...patch } : r)));

    const generate = async () => {
        try {
            const pts = await protocolServersApi.generate(machine === '' ? {} : { asset_ids: [machine] });
            if (!pts.length) {
                showApiSuccess(t('protocolServers.points.nothing_new'));
                return;
            }
            setRows((rs) => [...rs, ...pts]);
            setFresh((f) => new Set([...f, ...pts.map((p) => p.tag_id)]));
            showApiSuccess(t('protocolServers.points.generated', { count: pts.length }));
        } catch (e) {
            showApiError(e);
        }
    };
    const save = async () => {
        const bad = rows.find((r) => pointProblem(r) !== null || dup.has(r.tag_id));
        if (bad) {
            showApiError(new Error(t('protocolServers.points.fix_first', { alias: bad.alias ?? bad.tag_id })));
            return;
        }
        try {
            const res = await protocolServersApi.savePoints(rows);
            await qc.invalidateQueries({ queryKey: ['protocol-servers'] });
            showApiSuccess(t('protocolServers.points.saved', { count: res.saved }));
        } catch (e) {
            showApiError(e);
        }
    };
    const remove = async (tagId: number) => {
        if (fresh.has(tagId)) {
            setRows((rs) => rs.filter((r) => r.tag_id !== tagId));
            return;
        }
        try {
            await protocolServersApi.deletePoints([tagId]);
            await qc.invalidateQueries({ queryKey: ['protocol-servers', 'points'] });
        } catch (e) {
            showApiError(e);
        }
    };

    return (
        <div className="space-y-4">
            {!readOnly && (
                <div className="flex flex-wrap items-end gap-2">
                    <div className="w-64"><Label htmlFor="ps-machine">{t('protocolServers.points.from_machine')}</Label>
                        <MachineSelect id="ps-machine" value={machine} onChange={setMachine} allowAll /></div>
                    <Button variant="outline" onClick={() => void generate()}><Wand2 className="mr-2 size-4" />{t('protocolServers.points.generate')}</Button>
                    <Button onClick={() => void save()} disabled={!rows.length}><Save className="mr-2 size-4" />{t('protocolServers.save')}</Button>
                    <Button variant="ghost" onClick={refetch}><RefreshCw className="size-4" /></Button>
                </div>
            )}
            <p className="text-xs text-muted-foreground">{t('protocolServers.points.hint')}</p>
            <Input className="max-w-sm" placeholder={t('protocolServers.points.filter')} value={filter} onChange={(e) => setFilter(e.target.value)} />
            <div className="overflow-x-auto rounded-md border">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('protocolServers.points.tag')}</TableHead>
                            <TableHead>BACnet</TableHead>
                            <TableHead>{t('protocolServers.points.object_name')}</TableHead>
                            <TableHead>{t('protocolServers.points.opcua_path')}</TableHead>
                            <TableHead>{t('protocolServers.points.units')}</TableHead>
                            <TableHead>COV</TableHead>
                            <TableHead>{t('protocolServers.points.writable')}</TableHead>
                            <TableHead />
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {shown.length === 0 && (
                            <TableRow><TableCell colSpan={8} className="text-center text-sm text-muted-foreground">{t('protocolServers.points.empty')}</TableCell></TableRow>
                        )}
                        {shown.map((r) => {
                            const problem = pointProblem(r);
                            return (
                                <TableRow key={r.tag_id} className={problem || dup.has(r.tag_id) ? 'bg-red-50 dark:bg-red-950/30' : fresh.has(r.tag_id) ? 'bg-sky-50 dark:bg-sky-950/30' : ''}>
                                    <TableCell className="text-xs">
                                        <div className="font-medium">{r.alias ?? r.tag_id}</div>
                                        <div className="text-muted-foreground">{r.data_type}</div>
                                    </TableCell>
                                    <TableCell>
                                        <div className="flex items-center gap-1">
                                            <Switch checked={r.bacnet_enabled} disabled={readOnly} onCheckedChange={(v) => change(r.tag_id, { bacnet_enabled: v })} />
                                            <NativeSelect className="w-20" value={r.bacnet_type} disabled={readOnly}
                                                onChange={(e) => change(r.tag_id, { bacnet_type: e.target.value as BACnetType })}>
                                                {BACNET_TYPES.map((bt) => <option key={bt} value={bt}>{bt}</option>)}
                                            </NativeSelect>
                                            <Input className="w-20" type="number" value={r.bacnet_instance} disabled={readOnly}
                                                onChange={(e) => change(r.tag_id, { bacnet_instance: Number(e.target.value) })} />
                                        </div>
                                    </TableCell>
                                    <TableCell><Input className="min-w-48" value={r.bacnet_name} disabled={readOnly}
                                        onChange={(e) => change(r.tag_id, { bacnet_name: e.target.value })} /></TableCell>
                                    <TableCell>
                                        <div className="flex items-center gap-1">
                                            <Switch checked={r.opcua_enabled} disabled={readOnly} onCheckedChange={(v) => change(r.tag_id, { opcua_enabled: v })} />
                                            <Input className="min-w-48" value={r.opcua_path} disabled={readOnly}
                                                onChange={(e) => change(r.tag_id, { opcua_path: e.target.value })} />
                                        </div>
                                    </TableCell>
                                    <TableCell><Input className="w-20" value={r.units} disabled={readOnly}
                                        onChange={(e) => change(r.tag_id, { units: e.target.value })} /></TableCell>
                                    <TableCell><Input className="w-20" type="number" step="any" min={0} value={r.cov_increment} disabled={readOnly}
                                        onChange={(e) => change(r.tag_id, { cov_increment: Number(e.target.value) })} /></TableCell>
                                    <TableCell>
                                        <Switch checked={r.writable} disabled={readOnly || !COMMANDABLE.includes(r.bacnet_type)}
                                            onCheckedChange={(v) => change(r.tag_id, { writable: v })} />
                                        {problem && <div className="text-xs text-red-600">{t(`protocolServers.problem.${problem}`)}</div>}
                                        {dup.has(r.tag_id) && <div className="text-xs text-red-600">{t('protocolServers.problem.duplicate')}</div>}
                                    </TableCell>
                                    <TableCell>{!readOnly && (
                                        <Button variant="ghost" size="icon" aria-label={t('protocolServers.points.remove')} onClick={() => void remove(r.tag_id)}>
                                            <Trash2 className="size-4" />
                                        </Button>
                                    )}</TableCell>
                                </TableRow>
                            );
                        })}
                    </TableBody>
                </Table>
            </div>
        </div>
    );
}

function UsersTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const q = useQuery({ queryKey: ['protocol-servers', 'users'], queryFn: protocolServersApi.users });
    const [username, setUsername] = useState('');
    const [password, setPassword] = useState('');
    const [canWrite, setCanWrite] = useState(false);
    const save = async () => {
        try {
            await protocolServersApi.saveUser({ username, password, can_write: canWrite });
            setUsername(''); setPassword(''); setCanWrite(false);
            await qc.invalidateQueries({ queryKey: ['protocol-servers', 'users'] });
            showApiSuccess(t('protocolServers.saved'));
        } catch (e) {
            showApiError(e);
        }
    };
    const remove = async (id: number, name: string) => {
        if (!(await confirmAction({ title: t('protocolServers.users.delete_confirm', { name }), destructive: true }))) return;
        try {
            await protocolServersApi.deleteUser(id);
            await qc.invalidateQueries({ queryKey: ['protocol-servers', 'users'] });
        } catch (e) {
            showApiError(e);
        }
    };
    return (
        <Card>
            <CardHeader>
                <CardTitle>{t('protocolServers.users.title')}</CardTitle>
                <CardDescription>{t('protocolServers.users.hint')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
                <div className="flex flex-wrap items-end gap-2">
                    <div><Label htmlFor="ps-user">{t('protocolServers.users.username')}</Label>
                        <Input id="ps-user" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" /></div>
                    <div><Label htmlFor="ps-pass">{t('protocolServers.users.password')}</Label>
                        <Input id="ps-pass" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" /></div>
                    <div className="flex items-center gap-2 pb-2"><Switch id="ps-write" checked={canWrite} onCheckedChange={setCanWrite} />
                        <Label htmlFor="ps-write">{t('protocolServers.users.can_write')}</Label></div>
                    <Button onClick={() => void save()} disabled={!username}>{t('protocolServers.save')}</Button>
                </div>
                <Table>
                    <TableBody>
                        {(q.data ?? []).map((u) => (
                            <TableRow key={u.id}>
                                <TableCell>{u.username}</TableCell>
                                <TableCell>{u.can_write ? <Badge variant="warning">{t('protocolServers.users.can_write')}</Badge> : <Badge variant="muted">{t('protocolServers.users.read_only')}</Badge>}</TableCell>
                                <TableCell className="text-right">
                                    <Button variant="ghost" size="icon" aria-label={t('protocolServers.users.delete')} onClick={() => void remove(u.id, u.username)}><Trash2 className="size-4" /></Button>
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </CardContent>
        </Card>
    );
}

function CertificatesTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const q = useQuery({ queryKey: ['protocol-servers', 'certificates'], queryFn: protocolServersApi.certificates });
    const act = async (fn: () => Promise<void>) => {
        try {
            await fn();
            await qc.invalidateQueries({ queryKey: ['protocol-servers', 'certificates'] });
        } catch (e) {
            showApiError(e);
        }
    };
    const reset = async () => {
        if (!(await confirmAction({ title: t('protocolServers.certs.reset_confirm'), destructive: true }))) return;
        await act(protocolServersApi.resetServerCertificate);
    };
    const download = () => {
        const blob = new Blob([q.data?.server_certificate ?? ''], { type: 'application/x-pem-file' });
        const a = document.createElement('a');
        a.href = URL.createObjectURL(blob);
        a.download = 'openedge-opcua-server.pem';
        a.click();
        URL.revokeObjectURL(a.href);
    };
    return (
        <div className="space-y-4">
            <Card>
                <CardHeader>
                    <CardTitle>{t('protocolServers.certs.server')}</CardTitle>
                    <CardDescription>{q.data?.server_thumbprint ? `SHA-1 ${q.data.server_thumbprint}` : t('protocolServers.certs.none_yet')}</CardDescription>
                </CardHeader>
                <CardContent className="flex gap-2">
                    <Button variant="outline" disabled={!q.data?.server_certificate} onClick={download}>{t('protocolServers.certs.download')}</Button>
                    <Button variant="outline" disabled={!q.data?.server_certificate} onClick={() => void reset()}>{t('protocolServers.certs.reset')}</Button>
                </CardContent>
            </Card>
            <Card>
                <CardHeader>
                    <CardTitle>{t('protocolServers.certs.clients')}</CardTitle>
                    <CardDescription>{t('protocolServers.certs.clients_hint')}</CardDescription>
                </CardHeader>
                <CardContent>
                    <Table>
                        <TableBody>
                            {(q.data?.clients ?? []).map((c) => (
                                <TableRow key={c.thumbprint}>
                                    <TableCell className="text-xs"><div className="font-mono">{c.thumbprint}</div><div className="text-muted-foreground">{c.subject}</div></TableCell>
                                    <TableCell><Badge variant={c.status === 'trusted' ? 'success' : c.status === 'rejected' ? 'alarm' : 'warning'}>{t(`protocolServers.certs.status.${c.status}`)}</Badge></TableCell>
                                    <TableCell className="space-x-1 text-right">
                                        {c.status !== 'trusted' && <Button size="sm" variant="outline" onClick={() => void act(() => protocolServersApi.decideCertificate(c.thumbprint, 'trusted'))}>{t('protocolServers.certs.trust')}</Button>}
                                        {c.status !== 'rejected' && <Button size="sm" variant="outline" onClick={() => void act(() => protocolServersApi.decideCertificate(c.thumbprint, 'rejected'))}>{t('protocolServers.certs.reject')}</Button>}
                                        <Button size="icon" variant="ghost" aria-label={t('protocolServers.certs.forget')} onClick={() => void act(() => protocolServersApi.forgetCertificate(c.thumbprint))}><Trash2 className="size-4" /></Button>
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
        </div>
    );
}
