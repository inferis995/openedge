import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus, Radar, Trash2 } from '@/components/icons';
import { idsApi, type IdsSettings, type Sensor } from '@/api/otIdsRisk';
import { otApi } from '@/api/otAssets';
import { CertDialog, SensorDialog, TokenDialog } from '@/components/ot/ids/SensorDialogs';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtNum, fmtWhen } from '@/lib/mesFormat';
import { healthTone } from '@/lib/otIdsRisk';

const SEVERITIES = ['info', 'warning', 'high', 'critical', 'none'] as const;
const none = <span className="text-muted-foreground">–</span>;

/** A group of settings: what it is about on the left, its fields on the right. */
function Group({ title, children }: { title: string; children: ReactNode }) {
    return (
        <div className="grid gap-x-8 gap-y-4 p-4 lg:grid-cols-[13rem_minmax(0,1fr)]">
            <h3 className="font-semibold">{title}</h3>
            <div className="grid gap-x-8 gap-y-5 sm:grid-cols-2">{children}</div>
        </div>
    );
}

/** A number with what it counts beside it. */
function Amount({ id, value, unit, min, max, disabled, onChange }: { id: string; value: number; unit: string; min: number; max?: number; disabled: boolean; onChange: (v: number) => void }) {
    return (
        <div className="flex items-center gap-2 text-sm">
            <Input id={id} type="number" min={min} max={max} className="w-24" value={value} disabled={disabled} onChange={(e) => onChange(Number(e.target.value))} />
            <span className="text-muted-foreground">{unit}</span>
        </div>
    );
}

/**
 * Impostazioni › Moduli › Sensori IDS: the passive sensors (each with its
 * token, shown once), the learning period, which detections become alarms
 * and incidents, the thresholds.
 */
export default function OtIdsSettingsPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const sensors = useQuery({ queryKey: ['otids', 'sensors', org], queryFn: () => idsApi.sensors(org as number), enabled: !!org, refetchInterval: 30_000 });
    const settings = useQuery({ queryKey: ['otids', 'settings', org], queryFn: () => idsApi.settings(org as number), enabled: !!org });
    const options = useQuery({ queryKey: ['ota', 'options', org], queryFn: () => otApi.options(org as number), enabled: !!org });
    const [adding, setAdding] = useState(false);
    const [cert, setCert] = useState<Sensor | null>(null);
    const [token, setToken] = useState<Sensor | null>(null);
    const [draft, setForm] = useState<IdsSettings | null>(null);
    const form = draft ?? settings.data ?? null;
    const [learnDays, setLearnDays] = useState(7);
    const [forget, setForget] = useState(false);
    const refresh = () => void qc.invalidateQueries({ queryKey: ['otids'] });
    const save = useMutation({
        mutationFn: (f: IdsSettings) => idsApi.saveSettings(org as number, f),
        onSuccess: () => { setForm(null); refresh(); showApiSuccess(t('otids.set.saved')); }, onError: (e) => showApiError(e, t('otids.set.save_failed')),
    });
    const learn = useMutation({
        mutationFn: () => idsApi.learn(org as number, { days: learnDays, forget }),
        onSuccess: () => { refresh(); showApiSuccess(t('otids.set.learning_started')); }, onError: (e) => showApiError(e, t('otids.set.save_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const upd = (id: number, body: Parameters<typeof idsApi.updateSensor>[2]) =>
        idsApi.updateSensor(org, id, body).then(() => { refresh(); return true; }).catch((e) => { showApiError(e, t('otids.set.save_failed')); return false; });
    const rotate = async (s: Sensor) => {
        if (!(await confirmAction({ title: t('otids.set.rotate_q'), description: t('otids.set.rotate_help'), confirmLabel: t('otids.set.rotate') }))) return;
        try { setToken(await idsApi.rotateToken(org, s.id)); refresh(); } catch (e) { showApiError(e, t('otids.set.save_failed')); }
    };
    const remove = async (s: Sensor) => {
        if (!(await confirmAction({ title: t('otids.set.delete_q', { name: s.name }), description: t('otids.set.delete_help'), confirmLabel: t('otids.set.delete'), destructive: true }))) return;
        try { await idsApi.removeSensor(org, s.id); refresh(); } catch (e) { showApiError(e, t('otids.set.save_failed')); }
    };
    const severities = (
        SEVERITIES.map((s) => <option key={s} value={s}>{t(s === 'none' ? 'otids.sev.none' : s === 'info' ? 'otids.set.every_finding' : `otids.f.from_${s}`)}</option>)
    );
    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('otids.set.title')} description={t('otids.set.help')} secondaryActions={<OrgPicker />}
                actions={writer && <Button onClick={() => setAdding(true)}><Plus className="size-4" aria-hidden />{t('otids.add_sensor')}</Button>} />
            <Section title={t('otids.set.sensors')}>
                <QueryState isLoading={sensors.isLoading} error={sensors.data ? undefined : sensors.error} onRetry={() => void sensors.refetch()}>
                    {(sensors.data ?? []).length === 0 ? (
                        <div className="rounded-lg border bg-card"><EmptyState icon={Radar} title={t('otids.no_sensor')} description={t('otids.no_sensor_help')}
                            action={writer ? <Button variant="outline" onClick={() => setAdding(true)}>{t('otids.add_sensor')}</Button> : undefined} /></div>
                    ) : (
                        <div className="overflow-hidden rounded-lg border bg-card"><Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('otids.set.name')}</TableHead><TableHead>{t('otids.set.health')}</TableHead><TableHead>{t('otids.set.last')}</TableHead>
                                <TableHead>{t('otids.set.traffic')}</TableHead><TableHead>{t('otids.set.access')}</TableHead><TableHead>{t('otids.set.on')}</TableHead>
                                {writer && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}
                            </TableRow></TableHeader>
                            <TableBody>{(sensors.data ?? []).map((s) => {
                                const st = s.stats as Record<string, number>;
                                return (
                                    <TableRow key={s.id}>
                                        <TableCell><div><span className="font-medium">{s.name}</span><span className="block text-xs text-muted-foreground">{[s.zone_name, s.area_name && t('otids.set.alarms_in', { area: s.area_name })].filter(Boolean).join(', ')}</span></div></TableCell>
                                        <TableCell><StatusBadge tone={healthTone(s.health)}>{t(`otids.health.${s.health}`)}</StatusBadge></TableCell>
                                        <TableCell>{s.last_seen_at ? <div className="whitespace-nowrap">{fmtWhen(s.last_seen_at)}<span className="block text-xs text-muted-foreground"><span className="font-mono">{s.last_ip}</span>{s.version && `, ${t('otids.set.version', { v: s.version })}`}</span></div> : none}</TableCell>
                                        <TableCell><div>{t('otids.set.batches', { count: s.batches, n: fmtNum(s.batches) })}
                                            {(st.dropped ?? 0) > 0 && <span className="block text-xs text-status-warning">{t('otids.set.dropped', { count: st.dropped, n: fmtNum(st.dropped) })}</span>}
                                            {(st.queue_files ?? 0) > 1 && <span className="block text-xs text-muted-foreground">{t('otids.set.queued', { count: st.queue_files, n: fmtNum(st.queue_files) })}</span>}</div></TableCell>
                                        <TableCell><div className="whitespace-nowrap text-xs">{t('otids.set.token')} <span className="font-mono">{s.token_hint}</span>
                                            <span className="block text-muted-foreground" title={s.cert_sha256 || undefined}>{s.cert_sha256 ? <>{t('otids.set.cert')} <span className="font-mono">{s.cert_sha256.slice(0, 12)}…</span></> : t('otids.set.no_cert')}</span></div></TableCell>
                                        <TableCell><Switch aria-label={t('otids.set.on')} checked={s.enabled} disabled={!writer} onCheckedChange={(on) => void upd(s.id, { enabled: on })} /></TableCell>
                                        {writer && <TableCell><RowActions label={s.name} actions={[
                                            { id: 'rotate', label: t('otids.set.rotate'), onSelect: () => void rotate(s) },
                                            { id: 'cert', label: t('otids.set.cert_edit'), onSelect: () => setCert(s) },
                                            { id: 'delete', label: t('otids.set.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => void remove(s) },
                                        ]} /></TableCell>}
                                    </TableRow>
                                );
                            })}</TableBody>
                        </Table></div>
                    )}
                </QueryState>
            </Section>

            <QueryState skeleton="form" isLoading={settings.isLoading} error={form ? undefined : settings.error} onRetry={() => void settings.refetch()}>
                {form && (
                    <>
                        <Section title={t('otids.set.behavior')} description={t('otids.set.behavior_help')}>
                            <div className="space-y-4 rounded-lg border bg-card p-4 text-sm">
                                <p className="font-medium">{form.learning
                                    ? t('otids.learning_until', { date: fmtWhen(form.learning_until) })
                                    : form.learning_until ? t('otids.set.learned_until', { date: fmtWhen(form.learning_until) }) : t('otids.set.not_learning')}</p>
                                {writer && (
                                    <div className="flex flex-wrap items-center gap-x-6 gap-y-3">
                                        <div className="flex items-center gap-2">
                                            <label htmlFor="ld">{t('otids.set.learn_for')}</label>
                                            <Amount id="ld" min={1} max={90} value={learnDays} unit={t('otids.set.days')} disabled={false} onChange={setLearnDays} />
                                        </div>
                                        <label className="flex items-center gap-2"><Checkbox checked={forget} onCheckedChange={(v) => setForget(!!v)} />{t('otids.set.forget')}</label>
                                        <Button variant="outline" onClick={() => learn.mutate()} disabled={learn.isPending}>{t('otids.set.learn')}</Button>
                                    </div>
                                )}
                            </div>
                        </Section>
                        <Section title={t('otids.set.rules')}>
                            <form className="divide-y rounded-lg border bg-card text-sm" onSubmit={(e) => { e.preventDefault(); save.mutate(form); }}>
                                <Group title={t('otids.set.group_alarms')}>
                                    <Field htmlFor="al" label={t('otids.set.alarm_min')} hint={t('otids.set.alarm_min_help')}>
                                        <NativeSelect id="al" className="w-full max-w-60" value={form.alarm_min_severity} disabled={!writer} onChange={(e) => setForm({ ...form, alarm_min_severity: e.target.value as IdsSettings['alarm_min_severity'] })}>{severities}</NativeSelect></Field>
                                    <Field htmlFor="in" label={t('otids.set.incident_min')} hint={t(form.incidents_available ? 'otids.set.incident_min_help' : 'otids.set.incident_none')}>
                                        <NativeSelect id="in" className="w-full max-w-60" value={form.incident_min_severity} disabled={!writer || !form.incidents_available}
                                            onChange={(e) => setForm({ ...form, incident_min_severity: e.target.value as IdsSettings['incident_min_severity'] })}>{severities}</NativeSelect></Field>
                                </Group>
                                <Group title={t('otids.set.group_scans')}>
                                    <Field htmlFor="st" label={t('otids.set.scan_targets')} hint={t('otids.set.scan_targets_help')}>
                                        <Amount id="st" min={3} value={form.scan_targets} unit={t('otids.set.per_minute')} disabled={!writer} onChange={(v) => setForm({ ...form, scan_targets: v })} /></Field>
                                    <Field htmlFor="sh" label={t('otids.set.scan_hosts')} hint={t('otids.set.scan_hosts_help')}>
                                        <Amount id="sh" min={3} value={form.scan_hosts} unit={t('otids.set.per_minute')} disabled={!writer} onChange={(v) => setForm({ ...form, scan_hosts: v })} /></Field>
                                </Group>
                                <Group title={t('otids.set.group_times')}>
                                    <Field htmlFor="off" label={t('otids.set.off_hours')} hint={t('otids.set.off_hours_help')}>
                                        <Switch id="off" checked={form.off_hours} disabled={!writer} onCheckedChange={(v) => setForm({ ...form, off_hours: v })} /></Field>
                                    <Field htmlFor="om" label={t('otids.set.offline_minutes')} hint={t('otids.set.offline_minutes_help')}>
                                        <Amount id="om" min={2} value={form.offline_minutes} unit={t('otids.set.minutes')} disabled={!writer} onChange={(v) => setForm({ ...form, offline_minutes: v })} /></Field>
                                    <Field htmlFor="days" label={t('otids.set.learning_days')} hint={t('otids.set.learning_days_help')}>
                                        <Amount id="days" min={0} max={90} value={form.learning_days} unit={t('otids.set.days')} disabled={!writer} onChange={(v) => setForm({ ...form, learning_days: v })} /></Field>
                                    <Field htmlFor="rd" label={t('otids.set.retention')} hint={t('otids.set.retention_help')}>
                                        <Amount id="rd" min={30} value={form.retention_days} unit={t('otids.set.days')} disabled={!writer} onChange={(v) => setForm({ ...form, retention_days: v })} /></Field>
                                </Group>
                                {writer && <div className="flex flex-wrap items-center justify-end gap-2 p-4">
                                    {draft && <Button type="button" variant="outline" onClick={() => setForm(null)}>{t('common.cancel')}</Button>}
                                    <Button type="submit" disabled={!draft || save.isPending}>{t('otids.set.save')}</Button>
                                </div>}
                            </form>
                        </Section>
                    </>
                )}
            </QueryState>
            {adding && <SensorDialog org={org} options={options.data} onClose={() => setAdding(false)} onCreated={(s) => { setAdding(false); setToken(s); refresh(); }} />}
            {cert && <CertDialog sensor={cert} onClose={() => setCert(null)} onSave={(sha) => void upd(cert.id, { cert_sha256: sha }).then((ok) => { if (ok) setCert(null); })} />}
            {token && <TokenDialog sensor={token} onClose={() => setToken(null)} />}
        </div>
    );
}
