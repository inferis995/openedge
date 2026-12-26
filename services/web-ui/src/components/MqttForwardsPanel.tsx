import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { Plus, Share2 } from '@/components/icons';
import { forwardTopicExample, mqttForwardsApi, type MqttForward, type MqttForwardInput } from '@/api/mqttForwards';
import { sitesApi } from '@/api/sites';
import { FieldGroup } from '@/components/mes/common';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field, PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { timeAgo } from '@/lib/relativeTime';

const empty = (): MqttForwardInput => ({ name: '', host: '', port: 8883, tls: true, username: '', password: '', topic_prefix: '', qos: 1, site_ids: [] });

type Editing = { id?: number; f: MqttForwardInput };

/**
 * The organization's forwards: its tag values sent to brokers of somebody
 * else's (a MES, an energy platform). Only this organization's values, only
 * the sites chosen; nothing comes back from those brokers.
 */
export default function MqttForwardsPanel({ orgId }: { orgId: number }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [editing, setEditing] = useState<Editing | null>(null);

    const list = useQuery({
        queryKey: ['mqtt-forwards', orgId],
        queryFn: () => mqttForwardsApi.list(orgId),
        refetchInterval: 10000,
    });
    const forwards = list.data ?? [];
    const { data: sites = [] } = useQuery({ queryKey: ['sites-of-org', orgId], queryFn: () => sitesApi.getByOrg(orgId) });
    const refresh = () => void qc.invalidateQueries({ queryKey: ['mqtt-forwards', orgId] });

    const save = useMutation({
        mutationFn: (e: Editing) => (e.id ? mqttForwardsApi.update(orgId, e.id, e.f) : mqttForwardsApi.create(orgId, e.f).then(() => undefined)),
        onSuccess: () => { setEditing(null); refresh(); toast.success(t('mqttForwards.saved')); },
        onError: (e) => showApiError(e),
    });
    const test = useMutation({
        mutationFn: (e: Editing) => mqttForwardsApi.test(orgId, e.f, e.id),
        onSuccess: (r) => (r.ok ? toast.success(t('mqttForwards.test_ok')) : toast.error(t('mqttForwards.test_failed'), { description: r.error })),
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
    const askRemove = async (f: MqttForward) => {
        if (await confirmAction({ title: t('mqttForwards.delete_title', { name: f.name }), description: t('mqttForwards.delete_desc'), destructive: true })) remove.mutate(f.id);
    };

    const siteName = (id: number) => sites.find((s) => s.id === id)?.name ?? `#${id}`;
    const add = <Button onClick={() => setEditing({ f: empty() })}><Plus size={16} aria-hidden /> {t('mqttForwards.add')}</Button>;

    return (
        <>
            <SettingsPageHeader actions={forwards.length > 0 ? add : undefined} />
            <Section title={t('mqttForwards.title')} description={t('mqttForwards.intro')}>
                <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                    <div className="overflow-hidden rounded-lg border bg-card">
                        {forwards.length === 0 ? (
                            <EmptyState icon={Share2} title={t('settingsUx.empty.forwards_title')} description={t('settingsUx.empty.forwards_desc')} action={add} />
                        ) : (
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('mqttForwards.name')}</TableHead>
                                        <TableHead>{t('mqttForwards.status')}</TableHead>
                                        <TableHead>{t('mqttForwards.sites_col')}</TableHead>
                                        <TableHead className="text-right">{t('mqttForwards.sent')}</TableHead>
                                        <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {forwards.map((f) => (
                                        <TableRow key={f.id}>
                                            <TableCell className="align-top">
                                                <div className="min-w-0">
                                                    <p className="font-medium">{f.name}</p>
                                                    <p className="break-all font-mono text-xs text-muted-foreground">{f.tls ? 'mqtts' : 'mqtt'}://{f.host}:{f.port}</p>
                                                </div>
                                            </TableCell>
                                            <TableCell className="align-top">
                                                <div className="min-w-0">
                                                    <StatusBadge tone={!f.enabled ? 'neutral' : f.connected ? 'good' : 'critical'}>
                                                        {!f.enabled ? t('mqttForwards.paused') : f.connected ? t('mqttForwards.connected') : t('mqttForwards.disconnected')}
                                                    </StatusBadge>
                                                    {f.last_error && f.enabled && <p className="mt-1 max-w-72 break-words text-xs text-muted-foreground">{f.last_error}</p>}
                                                </div>
                                            </TableCell>
                                            <TableCell className="align-top">{f.site_ids.length ? f.site_ids.map(siteName).join(', ') : t('mqttForwards.all_sites')}</TableCell>
                                            <TableCell className="text-right align-top">
                                                <div>
                                                    {f.sent.toLocaleString(i18n.language)}
                                                    {f.last_sent_at && <p className="text-xs text-muted-foreground">{timeAgo(Date.parse(f.last_sent_at), i18n.language)}</p>}
                                                </div>
                                            </TableCell>
                                            <TableCell className="align-top">
                                                <RowActions label={f.name} actions={[
                                                    { id: 'edit', label: t('common.edit'), onSelect: () => setEditing({ id: f.id, f: toInput(f) }) },
                                                    { id: 'test', label: t('mqttForwards.test'), onSelect: () => test.mutate({ id: f.id, f: toInput(f) }), disabled: test.isPending },
                                                    { id: 'pause', label: f.enabled ? t('mqttForwards.pause') : t('mqttForwards.resume'), onSelect: () => toggle.mutate(f), disabled: toggle.isPending },
                                                    { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void askRemove(f) },
                                                ]} />
                                            </TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        )}
                    </div>
                </QueryState>

                <Dialog open={!!editing} onOpenChange={(o) => !o && setEditing(null)}>
                    <DialogContent className="max-w-xl">
                        <DialogHeader>
                            <DialogTitle>{editing?.id ? t('mqttForwards.edit_title') : t('mqttForwards.add_title')}</DialogTitle>
                            <DialogDescription>{t('mqttForwards.form_desc')}</DialogDescription>
                        </DialogHeader>
                        {editing && <ForwardForm value={editing.f} hasPassword={!!editing.id}
                            sites={sites.map((s) => ({ id: s.id, name: s.name }))}
                            onChange={(f) => setEditing({ ...editing, f })} />}
                        <DialogFooter>
                            <Button variant="outline" className="sm:mr-auto" disabled={!editing || test.isPending}
                                onClick={() => editing && test.mutate(editing)}>{t('mqttForwards.test')}</Button>
                            <Button variant="outline" onClick={() => setEditing(null)}>{t('common.cancel')}</Button>
                            <Button disabled={!editing || save.isPending || !editing.f.name.trim() || !editing.f.host.trim()}
                                onClick={() => editing && save.mutate(editing)}>{t('common.save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            </Section>
        </>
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
        <div className="space-y-5">
            <Field label={t('mqttForwards.name')} htmlFor="fw-name">
                <Input id="fw-name" value={value.name} placeholder={t('mqttForwards.name_ph')} onChange={(e) => set('name', e.target.value)} />
            </Field>
            <FieldGroup title={t('mqttForwards.group_broker')}>
                <div className="grid grid-cols-[minmax(0,1fr)_6.5rem] gap-4 sm:col-span-2">
                    <Field label={t('mqttForwards.host')} htmlFor="fw-host">
                        <Input id="fw-host" value={value.host} placeholder="broker.example.com" onChange={(e) => set('host', e.target.value)} />
                    </Field>
                    <Field label={t('mqttForwards.port')} htmlFor="fw-port">
                        <Input id="fw-port" type="number" value={value.port}
                            onChange={(e) => { const p = Number(e.target.value) || 0; onChange({ ...value, port: p, tls: p === 8883 ? true : value.tls }); }} />
                    </Field>
                </div>
                <label className="flex items-center gap-3 text-sm sm:col-span-2">
                    <Switch checked={value.tls} onCheckedChange={(v) => set('tls', v)} /> {t('mqttForwards.tls')}
                </label>
                <Field label={t('mqttForwards.username')} htmlFor="fw-user">
                    <Input id="fw-user" value={value.username ?? ''} autoComplete="off" onChange={(e) => set('username', e.target.value)} />
                </Field>
                <Field label={t('mqttForwards.password')} htmlFor="fw-pass" hint={hasPassword ? t('mqttForwards.password_keep') : undefined}>
                    <PasswordInput id="fw-pass" value={value.password ?? ''} autoComplete="new-password" onChange={(e) => set('password', e.target.value)} />
                </Field>
            </FieldGroup>
            <FieldGroup title={t('mqttForwards.group_data')}>
                <Field label={t('mqttForwards.prefix')} htmlFor="fw-prefix" optional className="sm:col-span-2"
                    hint={<>{t('mqttForwards.prefix_hint')} <span className="break-all font-mono">{forwardTopicExample(value.topic_prefix ?? '', t('mqttForwards.topic_path'))}</span></>}>
                    <Input id="fw-prefix" value={value.topic_prefix ?? ''} placeholder="plant/line-1" className="font-mono" onChange={(e) => set('topic_prefix', e.target.value)} />
                </Field>
                <div role="group" aria-labelledby="fw-sites" className="space-y-1.5 sm:col-span-2">
                    <p id="fw-sites" className="text-sm font-medium">{t('mqttForwards.sites')}</p>
                    <div className="grid gap-x-4 gap-y-1 sm:grid-cols-2">
                        {sites.map((s) => (
                            <label key={s.id} className="flex items-center gap-2 py-1 text-sm">
                                <Checkbox checked={chosen.has(s.id)} onCheckedChange={(on) => {
                                    const next = new Set(chosen);
                                    if (on) next.add(s.id); else next.delete(s.id);
                                    set('site_ids', [...next]);
                                }} />
                                {s.name}
                            </label>
                        ))}
                    </div>
                    <p className="text-xs text-muted-foreground">{t('mqttForwards.sites_hint')}</p>
                </div>
            </FieldGroup>
        </div>
    );
}
