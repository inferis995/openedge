import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Copy, KeyRound, Plus, Radar, Trash2 } from 'lucide-react';
import { idsApi, type IdsSettings, type Sensor } from '@/api/otIdsRisk';
import { otApi } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { OrgPicker } from '@/components/assessment/common';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { healthTone } from '@/lib/otIdsRisk';

const sel = 'h-9 rounded-md border border-input bg-background px-2 text-sm';
const SEVERITIES = ['info', 'warning', 'high', 'critical', 'none'] as const;

/**
 * Impostazioni › Moduli › Sensori IDS: the passive sensors (each with its
 * token, shown once), the learning period, which detections become alarms
 * and incidents, the thresholds.
 */
export default function OtIdsSettingsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const sensors = useQuery({ queryKey: ['otids', 'sensors', org], queryFn: () => idsApi.sensors(org as number), enabled: !!org, refetchInterval: 30_000 });
    const settings = useQuery({ queryKey: ['otids', 'settings', org], queryFn: () => idsApi.settings(org as number), enabled: !!org });
    const options = useQuery({ queryKey: ['ota', 'options', org], queryFn: () => otApi.options(org as number), enabled: !!org });
    const [name, setName] = useState('');
    const [area, setArea] = useState(0);
    const [zone, setZone] = useState(0);
    const [token, setToken] = useState<Sensor | null>(null);
    const [draft, setForm] = useState<IdsSettings | null>(null);
    const form = draft ?? settings.data ?? null;
    const [learnDays, setLearnDays] = useState(7);
    const [forget, setForget] = useState(false);
    const refresh = () => void qc.invalidateQueries({ queryKey: ['otids'] });
    const create = useMutation({
        mutationFn: () => idsApi.createSensor(org as number, { name, area_id: area || undefined, zone_id: zone || undefined }),
        onSuccess: (s) => { setName(''); setToken(s); refresh(); }, onError: (e) => showApiError(e, t('otids.set.save_failed')),
    });
    const save = useMutation({
        mutationFn: (f: IdsSettings) => idsApi.saveSettings(org as number, f),
        onSuccess: () => { setForm(null); refresh(); showApiSuccess(t('otids.set.saved')); }, onError: (e) => showApiError(e, t('otids.set.save_failed')),
    });
    const learn = useMutation({
        mutationFn: () => idsApi.learn(org as number, { days: learnDays, forget }),
        onSuccess: () => { refresh(); showApiSuccess(t('otids.set.learning_started')); }, onError: (e) => showApiError(e, t('otids.set.save_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const lang = i18n.language;
    const fmt = (s: string | null) => (s ? new Date(s).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'short' }) : '—');
    const upd = (id: number, body: Parameters<typeof idsApi.updateSensor>[2]) =>
        void idsApi.updateSensor(org, id, body).then(refresh).catch((e) => showApiError(e, t('otids.set.save_failed')));
    return (
        <div className="space-y-6">
            <PageHeader title={t('otids.set.title')} icon={Radar} description={t('otids.set.help')} secondaryActions={<OrgPicker />} />
            <section className="space-y-2">
                <h2 className="text-base font-semibold">{t('otids.set.sensors')}</h2>
                <p className="text-sm text-muted-foreground">{t('otids.set.sensors_help')}</p>
                {writer && (
                    <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); if (name.trim()) create.mutate(); }}>
                        <div className="space-y-1"><Label htmlFor="sn-name">{t('otids.set.name')}</Label>
                            <Input id="sn-name" className="w-56" value={name} onChange={(e) => setName(e.target.value)} placeholder={t('otids.set.name_ph')} /></div>
                        <div className="space-y-1"><Label htmlFor="sn-area">{t('otids.set.area')}</Label>
                            <select id="sn-area" className={sel} value={area} onChange={(e) => setArea(Number(e.target.value))}>
                                <option value={0}>{t('otids.set.area_first')}</option>
                                {(options.data?.areas ?? []).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
                            </select></div>
                        <div className="space-y-1"><Label htmlFor="sn-zone">{t('otids.set.zone')}</Label>
                            <select id="sn-zone" className={sel} value={zone} onChange={(e) => setZone(Number(e.target.value))}>
                                <option value={0}>—</option>
                                {(options.data?.zones ?? []).map((z) => <option key={z.id} value={z.id}>{z.name}</option>)}
                            </select></div>
                        <Button type="submit" size="sm" disabled={!name.trim() || create.isPending}><Plus className="mr-1 size-4" aria-hidden />{t('otids.add_sensor')}</Button>
                    </form>
                )}
                <QueryState isLoading={sensors.isLoading} error={sensors.error} onRetry={() => void sensors.refetch()}>
                    <div className="overflow-x-auto rounded-md border"><Table>
                        <TableHeader><TableRow><TableHead>{t('otids.set.name')}</TableHead><TableHead>{t('otids.set.health')}</TableHead><TableHead>{t('otids.set.last')}</TableHead>
                            <TableHead>{t('otids.set.traffic')}</TableHead><TableHead>{t('otids.set.token')}</TableHead><TableHead>{t('otids.set.cert')}</TableHead>
                            <TableHead>{t('otids.set.on')}</TableHead><TableHead /></TableRow></TableHeader>
                        <TableBody>{(sensors.data ?? []).map((s) => {
                            const st = s.stats as Record<string, number>;
                            return (
                                <TableRow key={s.id}>
                                    <TableCell className="text-sm">{s.name}<div className="text-xs text-muted-foreground">{[s.area_name, s.zone_name].filter(Boolean).join(' · ')}</div></TableCell>
                                    <TableCell><StatusBadge tone={healthTone(s.health)}>{t(`otids.health.${s.health}`)}</StatusBadge></TableCell>
                                    <TableCell className="text-xs">{fmt(s.last_seen_at)}<div className="text-muted-foreground">{s.last_ip} {s.version}</div></TableCell>
                                    <TableCell className="text-xs">{t('otids.set.batches', { count: s.batches })}
                                        {(st.dropped ?? 0) > 0 && <div className="text-amber-700 dark:text-amber-400">{t('otids.set.dropped', { count: st.dropped })}</div>}
                                        {(st.queue_files ?? 0) > 1 && <div className="text-muted-foreground">{t('otids.set.queued', { count: st.queue_files })}</div>}</TableCell>
                                    <TableCell className="font-mono text-xs">{s.token_hint}</TableCell>
                                    <TableCell className="max-w-40 truncate font-mono text-xs" title={s.cert_sha256}>{s.cert_sha256 ? s.cert_sha256.slice(0, 12) + '…' : '—'}</TableCell>
                                    <TableCell><Switch aria-label={t('otids.set.on')} checked={s.enabled} disabled={!writer} onCheckedChange={(on) => upd(s.id, { enabled: on })} /></TableCell>
                                    <TableCell className="whitespace-nowrap">{writer && <>
                                        <Button size="sm" variant="outline" onClick={() => void (async () => {
                                            if (!(await confirmAction({ title: t('otids.set.rotate_q'), description: t('otids.set.rotate_help') }))) return;
                                            try { setToken(await idsApi.rotateToken(org, s.id)); refresh(); } catch (e) { showApiError(e, t('otids.set.save_failed')); }
                                        })()}><KeyRound className="mr-1 size-3.5" aria-hidden />{t('otids.set.rotate')}</Button>
                                        <Button size="sm" variant="ghost" onClick={() => {
                                            const v = window.prompt(t('otids.set.cert_prompt'), s.cert_sha256);
                                            if (v !== null) upd(s.id, { cert_sha256: v });
                                        }}>{t('otids.set.cert_edit')}</Button>
                                        <Button size="icon" variant="ghost" aria-label={t('common.delete')} onClick={() => void (async () => {
                                            if (!(await confirmAction({ title: t('otids.set.delete_q'), destructive: true }))) return;
                                            try { await idsApi.removeSensor(org, s.id); refresh(); } catch (e) { showApiError(e, t('otids.set.save_failed')); }
                                        })()}><Trash2 className="size-4" /></Button>
                                    </>}</TableCell>
                                </TableRow>
                            );
                        })}</TableBody>
                    </Table></div>
                </QueryState>
            </section>

            {form && (
                <section className="space-y-3">
                    <h2 className="text-base font-semibold">{t('otids.set.behaviour')}</h2>
                    <div className="rounded-md border p-3 text-sm">
                        {form.learning
                            ? t('otids.learning_until', { date: fmt(form.learning_until) })
                            : form.learning_until ? t('otids.set.learned_until', { date: fmt(form.learning_until) }) : t('otids.set.not_learning')}
                        {writer && (
                            <div className="mt-2 flex flex-wrap items-center gap-2">
                                <Label htmlFor="ld">{t('otids.set.learn_days')}</Label>
                                <Input id="ld" type="number" min={1} max={90} className="h-8 w-20" value={learnDays} onChange={(e) => setLearnDays(Number(e.target.value))} />
                                <label className="flex items-center gap-1 text-xs"><input type="checkbox" checked={forget} onChange={(e) => setForget(e.target.checked)} />{t('otids.set.forget')}</label>
                                <Button size="sm" variant="outline" onClick={() => learn.mutate()} disabled={learn.isPending}>{t('otids.set.learn')}</Button>
                            </div>
                        )}
                    </div>
                    <form className="grid max-w-3xl gap-3 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); save.mutate(form); }}>
                        <Field id="days" label={t('otids.set.learning_days')} help={t('otids.set.learning_days_help')}>
                            <Input id="days" type="number" min={0} max={90} value={form.learning_days} disabled={!writer} onChange={(e) => setForm({ ...form, learning_days: Number(e.target.value) })} /></Field>
                        <Field id="off" label={t('otids.set.off_hours')} help={t('otids.set.off_hours_help')}>
                            <Switch id="off" checked={form.off_hours} disabled={!writer} onCheckedChange={(v) => setForm({ ...form, off_hours: v })} /></Field>
                        <Field id="st" label={t('otids.set.scan_targets')} help={t('otids.set.scan_targets_help')}>
                            <Input id="st" type="number" min={3} value={form.scan_targets} disabled={!writer} onChange={(e) => setForm({ ...form, scan_targets: Number(e.target.value) })} /></Field>
                        <Field id="sh" label={t('otids.set.scan_hosts')} help={t('otids.set.scan_hosts_help')}>
                            <Input id="sh" type="number" min={3} value={form.scan_hosts} disabled={!writer} onChange={(e) => setForm({ ...form, scan_hosts: Number(e.target.value) })} /></Field>
                        <Field id="al" label={t('otids.set.alarm_min')} help={t('otids.set.alarm_min_help')}>
                            <select id="al" className={sel} value={form.alarm_min_severity} disabled={!writer} onChange={(e) => setForm({ ...form, alarm_min_severity: e.target.value as IdsSettings['alarm_min_severity'] })}>
                                {SEVERITIES.map((s) => <option key={s} value={s}>{t(`otids.sev.${s}`)}</option>)}</select></Field>
                        <Field id="in" label={t('otids.set.incident_min')} help={form.incidents_available ? t('otids.set.incident_min_help') : t('otids.set.incident_none')}>
                            <select id="in" className={sel} value={form.incident_min_severity} disabled={!writer || !form.incidents_available}
                                onChange={(e) => setForm({ ...form, incident_min_severity: e.target.value as IdsSettings['incident_min_severity'] })}>
                                {SEVERITIES.map((s) => <option key={s} value={s}>{t(`otids.sev.${s}`)}</option>)}</select></Field>
                        <Field id="om" label={t('otids.set.offline_minutes')} help={t('otids.set.offline_minutes_help')}>
                            <Input id="om" type="number" min={2} value={form.offline_minutes} disabled={!writer} onChange={(e) => setForm({ ...form, offline_minutes: Number(e.target.value) })} /></Field>
                        <Field id="rd" label={t('otids.set.retention')} help={t('otids.set.retention_help')}>
                            <Input id="rd" type="number" min={30} value={form.retention_days} disabled={!writer} onChange={(e) => setForm({ ...form, retention_days: Number(e.target.value) })} /></Field>
                        {writer && <div className="sm:col-span-2"><Button type="submit" disabled={save.isPending}>{t('common.save')}</Button></div>}
                    </form>
                </section>
            )}
            {token && <TokenDialog sensor={token} onClose={() => setToken(null)} />}
        </div>
    );
}

function Field({ id, label, help, children }: { id: string; label: string; help: string; children: React.ReactNode }) {
    return (
        <div className="space-y-1">
            <Label htmlFor={id}>{label}</Label>
            {children}
            <p className="text-xs text-muted-foreground">{help}</p>
        </div>
    );
}

function TokenDialog({ sensor, onClose }: { sensor: Sensor; onClose: () => void }) {
    const { t } = useTranslation();
    const origin = typeof window !== 'undefined' ? window.location.origin : 'https://openedge.example.com';
    const env = `OT_SENSOR_URL=${origin}\nOT_SENSOR_TOKEN=${sensor.token}\nOT_SENSOR_INTERFACE=eth1\ndocker compose --profile ot-sensor up -d ot-sensor`;
    const copy = (s: string) => void navigator.clipboard?.writeText(s).then(() => showApiSuccess(t('otids.set.copied')));
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('otids.set.token_title', { name: sensor.name })}</DialogTitle>
                    <DialogDescription>{t('otids.set.token_once')}</DialogDescription>
                </DialogHeader>
                <div className="flex items-center gap-2">
                    <code className="flex-1 break-all rounded bg-muted p-2 text-xs">{sensor.token}</code>
                    <Button size="icon" variant="outline" aria-label={t('otids.set.copy')} onClick={() => copy(sensor.token ?? '')}><Copy className="size-4" /></Button>
                </div>
                <p className="text-sm">{t('otids.set.token_how')}</p>
                <pre className="overflow-x-auto rounded bg-muted p-2 text-xs">{env}</pre>
                <DialogFooter><Button onClick={onClose}>{t('otids.set.token_saved')}</Button></DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
