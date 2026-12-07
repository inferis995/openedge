import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Pause, Pencil, Play, Plus, Send, Share2, Trash2 } from 'lucide-react';
import { EmptyState } from '@/components/ui/empty-state';
import { useInSettings } from '@/components/settings/settings-area';
import { toast } from 'sonner';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { forwardTopicExample, mqttForwardsApi, MqttForward, MqttForwardInput } from '@/api/mqttForwards';
import { sitesApi } from '@/api/sites';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';

const empty = (): MqttForwardInput => ({ name: '', host: '', port: 8883, tls: true, username: '', password: '', topic_prefix: '', qos: 1, site_ids: [] });

/**
 * The organization's forwards: its tag values sent to brokers of somebody
 * else's (a MES, an energy platform). Only this organization's values, only
 * the sites chosen; nothing comes back from those brokers.
 */
export default function MqttForwardsPanel({ orgId }: { orgId: number }) {
    const { t } = useTranslation();
    const inSettings = useInSettings();
    const qc = useQueryClient();
    const [editing, setEditing] = useState<{ id?: number; f: MqttForwardInput } | null>(null);

    const { data: forwards = [] } = useQuery({
        queryKey: ['mqtt-forwards', orgId],
        queryFn: () => mqttForwardsApi.list(orgId),
        refetchInterval: 10000,
    });
    const { data: sites = [] } = useQuery({ queryKey: ['sites-of-org', orgId], queryFn: () => sitesApi.getByOrg(orgId) });
    const refresh = () => void qc.invalidateQueries({ queryKey: ['mqtt-forwards', orgId] });

    const save = useMutation({
        mutationFn: (e: { id?: number; f: MqttForwardInput }) =>
            e.id ? mqttForwardsApi.update(orgId, e.id, e.f) : mqttForwardsApi.create(orgId, e.f).then(() => undefined),
        onSuccess: () => { setEditing(null); refresh(); toast.success(t('mqttForwards.saved')); },
        onError: (e) => showApiError(e),
    });
    const test = useMutation({
        mutationFn: (e: { id?: number; f: MqttForwardInput }) => mqttForwardsApi.test(orgId, e.f, e.id),
        onSuccess: (r) => (r.ok ? toast.success(t('mqttForwards.test_ok')) : toast.error(t('mqttForwards.test_failed', { error: r.error }))),
        onError: (e) => showApiError(e),
    });
    const toggle = useMutation({
        mutationFn: (f: MqttForward) => mqttForwardsApi.update(orgId, f.id, toInput(f, { enabled: !f.enabled })),
        onSuccess: refresh,
        onError: (e) => showApiError(e),
    });
    const remove = useMutation({
        mutationFn: (id: number) => mqttForwardsApi.remove(orgId, id),
        onSuccess: refresh,
        onError: (e) => showApiError(e),
    });

    const siteName = (id: number) => sites.find((s) => s.id === id)?.name ?? `#${id}`;

    return (
        <div className={inSettings ? 'space-y-4' : 'space-y-3 rounded-md border p-4'}>
            <div className="flex items-start justify-between gap-2">
                <div>
                    {/* In the settings area the page header already names it. */}
                    {!inSettings && <div className="font-medium">{t('mqttForwards.title')}</div>}
                    <p className="text-sm text-muted-foreground">{t('mqttForwards.intro')}</p>
                </div>
                <Button size="sm" onClick={() => setEditing({ f: empty() })}><Plus size={14} /> {t('mqttForwards.add')}</Button>
            </div>
            {forwards.length === 0 ? (
                <EmptyState icon={Share2} className="rounded-lg border border-dashed"
                    title={t('settingsUx.empty.forwards_title')} description={t('settingsUx.empty.forwards_desc')}
                    action={<Button size="sm" variant="outline" onClick={() => setEditing({ f: empty() })}><Plus size={14} /> {t('mqttForwards.add')}</Button>} />
            ) : (
                <ul className="divide-y rounded-md border">
                    {forwards.map((f) => (
                        <li key={f.id} className="flex flex-wrap items-center gap-2 p-2 text-sm">
                            <span className="font-medium">{f.name}</span>
                            <span className="font-mono text-xs text-muted-foreground">{f.tls ? 'mqtts' : 'mqtt'}://{f.host}:{f.port}</span>
                            <Badge variant={!f.enabled ? 'outline' : f.connected ? 'default' : 'destructive'}>
                                {!f.enabled ? t('mqttForwards.paused') : f.connected ? t('mqttForwards.connected') : t('mqttForwards.disconnected')}
                            </Badge>
                            <span className="text-xs text-muted-foreground">
                                {f.site_ids.length ? f.site_ids.map(siteName).join(', ') : t('mqttForwards.all_sites')}
                                {' · '}{t('mqttForwards.sent', { count: f.sent })}
                            </span>
                            {f.last_error && f.enabled && <span className="text-xs text-destructive">{f.last_error}</span>}
                            <div className="flex-1" />
                            <Button variant="ghost" size="icon" className="size-7" title={t('mqttForwards.test')}
                                onClick={() => test.mutate({ id: f.id, f: toInput(f) })}><Send size={14} /></Button>
                            <Button variant="ghost" size="icon" className="size-7" onClick={() => toggle.mutate(f)}
                                title={f.enabled ? t('mqttForwards.pause') : t('mqttForwards.resume')}>
                                {f.enabled ? <Pause size={14} /> : <Play size={14} />}
                            </Button>
                            <Button variant="ghost" size="icon" className="size-7" title={t('common.edit')}
                                onClick={() => setEditing({ id: f.id, f: toInput(f) })}><Pencil size={14} /></Button>
                            <Button variant="ghost" size="icon" className="size-7" title={t('common.delete')}
                                onClick={() => void confirmAction({ title: t('mqttForwards.delete_title', { name: f.name }),
                                    description: t('mqttForwards.delete_desc') }).then((ok) => ok && remove.mutate(f.id))}>
                                <Trash2 size={14} />
                            </Button>
                        </li>
                    ))}
                </ul>
            )}

            <Dialog open={!!editing} onOpenChange={(o) => !o && setEditing(null)}>
                <DialogContent className="max-w-lg">
                    <DialogHeader><DialogTitle>{editing?.id ? t('mqttForwards.edit_title') : t('mqttForwards.add_title')}</DialogTitle></DialogHeader>
                    {editing && <ForwardForm value={editing.f} hasPassword={!!editing.id}
                        sites={sites.map((s) => ({ id: s.id, name: s.name }))}
                        onChange={(f) => setEditing({ ...editing, f })} />}
                    <DialogFooter className="gap-2">
                        <Button variant="outline" disabled={!editing || test.isPending}
                            onClick={() => editing && test.mutate(editing)}><Send size={14} /> {t('mqttForwards.test')}</Button>
                        <Button disabled={!editing || save.isPending || !editing.f.name.trim() || !editing.f.host.trim()}
                            onClick={() => editing && save.mutate(editing)}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function toInput(f: MqttForward, over: Partial<MqttForwardInput> = {}): MqttForwardInput {
    return { name: f.name, host: f.host, port: f.port, tls: f.tls, username: f.username, password: '', topic_prefix: f.topic_prefix,
        qos: f.qos, site_ids: f.site_ids, area_ids: f.area_ids, gateway_ids: f.gateway_ids, enabled: f.enabled, ...over };
}

function ForwardForm({ value, onChange, sites, hasPassword }: {
    value: MqttForwardInput; onChange: (f: MqttForwardInput) => void; sites: { id: number; name: string }[]; hasPassword: boolean;
}) {
    const { t } = useTranslation();
    const set = (k: keyof MqttForwardInput, v: unknown) => onChange({ ...value, [k]: v });
    const chosen = new Set(value.site_ids ?? []);
    return (
        <div className="space-y-3 text-sm">
            <div className="grid gap-1">
                <Label htmlFor="fw-name">{t('mqttForwards.name')}</Label>
                <Input id="fw-name" value={value.name} placeholder={t('mqttForwards.name_ph')} onChange={(e) => set('name', e.target.value)} />
            </div>
            <div className="grid grid-cols-3 gap-2">
                <div className="col-span-2 grid gap-1">
                    <Label htmlFor="fw-host">{t('mqttForwards.host')}</Label>
                    <Input id="fw-host" value={value.host} placeholder="broker.cliente.it" onChange={(e) => set('host', e.target.value)} />
                </div>
                <div className="grid gap-1">
                    <Label htmlFor="fw-port">{t('mqttForwards.port')}</Label>
                    <Input id="fw-port" type="number" value={value.port}
                        onChange={(e) => { const p = Number(e.target.value) || 0; onChange({ ...value, port: p, tls: p === 8883 ? true : value.tls }); }} />
                </div>
            </div>
            <label className="flex items-center gap-2">
                <Switch checked={value.tls} onCheckedChange={(v) => set('tls', v)} /> {t('mqttForwards.tls')}
            </label>
            <div className="grid grid-cols-2 gap-2">
                <div className="grid gap-1">
                    <Label htmlFor="fw-user">{t('mqttForwards.username')}</Label>
                    <Input id="fw-user" value={value.username ?? ''} autoComplete="off" onChange={(e) => set('username', e.target.value)} />
                </div>
                <div className="grid gap-1">
                    <Label htmlFor="fw-pass">{t('mqttForwards.password')}</Label>
                    <Input id="fw-pass" type="password" value={value.password ?? ''} autoComplete="new-password"
                        placeholder={hasPassword ? t('mqttForwards.password_keep') : ''} onChange={(e) => set('password', e.target.value)} />
                </div>
            </div>
            <div className="grid gap-1">
                <Label htmlFor="fw-prefix">{t('mqttForwards.prefix')}</Label>
                <Input id="fw-prefix" value={value.topic_prefix ?? ''} placeholder="aeroporto/bms" onChange={(e) => set('topic_prefix', e.target.value)} />
                <p className="text-[11px] text-muted-foreground font-mono">{forwardTopicExample(value.topic_prefix ?? '')}</p>
            </div>
            <div className="grid gap-1">
                <Label>{t('mqttForwards.sites')}</Label>
                <p className="text-[11px] text-muted-foreground">{t('mqttForwards.sites_hint')}</p>
                <div className="flex flex-wrap gap-3">
                    {sites.map((s) => (
                        <label key={s.id} className="flex items-center gap-1">
                            <input type="checkbox" checked={chosen.has(s.id)} onChange={(e) => {
                                const next = new Set(chosen);
                                if (e.target.checked) next.add(s.id); else next.delete(s.id);
                                set('site_ids', [...next]);
                            }} />
                            {s.name}
                        </label>
                    ))}
                </div>
            </div>
        </div>
    );
}
