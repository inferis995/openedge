import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Pencil, Plus, RadioTower, RefreshCw, Send, Trash2 } from '@/components/icons';
import { siemApi, type Destination, type DestinationInput, type Format, type Transport } from '@/api/siem';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { InfoTip } from '@/components/verticals/kit';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { showApiError } from '@/lib/api-error-handler';
import type { StatusTone } from '@/lib/status';
import { NativeSelect } from '@/components/ui/native-select';
const STATE_TONE: Record<Destination['status']['state'], StatusTone> = {
    ok: 'good', retrying: 'warning', failing: 'critical', overflow: 'critical', idle: 'neutral', disabled: 'neutral',
};

/**
 * Impostazioni › Moduli › Esportazione SIEM: where the security events go,
 * in which format, and how each destination is doing (queue, last error).
 * A global administrator also manages the platform-wide destinations.
 */
export default function SiemSettingsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { org, isGlobal } = useAssessmentOrg();
    const [platform, setPlatform] = useState(false);
    const [editing, setEditing] = useState<Destination | 'new' | null>(null);
    const [deleting, setDeleting] = useState<Destination | null>(null);
    const scopeOrg = platform ? null : org;
    const meta = useQuery({ queryKey: ['siem', 'meta', org], queryFn: () => siemApi.meta(org), enabled: !!org || isGlobal });
    const list = useQuery({ queryKey: ['siem', 'list', scopeOrg, platform], queryFn: () => siemApi.list(scopeOrg, platform), enabled: platform || !!org,
        refetchInterval: 10_000 });
    const invalidate = () => void qc.invalidateQueries({ queryKey: ['siem'] });
    const test = useMutation({
        mutationFn: (d: Destination) => siemApi.test(scopeOrg, platform, d.id),
        onSuccess: (r) => (r.ok ? toast.success(t('siem.test_ok', { ms: r.latency_ms })) : toast.error(t('siem.test_failed', { error: r.error }))),
        onError: (e) => showApiError(e, t('siem.test_failed', { error: '' })),
    });
    const retry = useMutation({
        mutationFn: (d: Destination) => siemApi.retry(scopeOrg, platform, d.id),
        onSuccess: (r) => { if (r.error) toast.error(r.error); else toast.success(t('siem.retry_ok', { count: r.sent })); invalidate(); },
        onError: (e) => showApiError(e, t('siem.save_failed')),
    });
    const toggle = useMutation({
        mutationFn: (d: Destination) => siemApi.save(scopeOrg, platform, { enabled: !d.enabled }, d.id),
        onSuccess: invalidate,
        onError: (e) => showApiError(e, t('siem.save_failed')),
    });
    const remove = useMutation({
        mutationFn: (d: Destination) => siemApi.remove(scopeOrg, platform, d.id),
        onSuccess: invalidate,
        onError: (e) => showApiError(e, t('siem.save_failed')),
    });
    if (!org && !isGlobal) return <p className="p-6 text-muted-foreground">{t('nis2.pick_org')}</p>;
    const nf = new Intl.NumberFormat(i18n.language);
    const fmt = (ts?: string) => (ts ? new Date(ts).toLocaleString(i18n.language) : '—');
    return (
        <div className="space-y-4">
            <PageHeader title={t('siem.title')} icon={RadioTower} description={t('siem.help')}
                secondaryActions={isGlobal ? (
                    <div role="group" aria-label={t('siem.scope')} className="inline-flex rounded-md border p-0.5">
                        <Button size="sm" variant={!platform ? 'secondary' : 'ghost'} aria-pressed={!platform} onClick={() => setPlatform(false)} disabled={!org}>{t('siem.scope_org')}</Button>
                        <Button size="sm" variant={platform ? 'secondary' : 'ghost'} aria-pressed={platform} onClick={() => setPlatform(true)}>{t('siem.scope_platform')}</Button>
                    </div>
                ) : undefined}
                actions={<Button onClick={() => setEditing('new')}><Plus className="mr-1 size-4" aria-hidden />{t('siem.new')}</Button>} />
            {platform && <p className="rounded-md border border-status-info/40 bg-status-info/10 p-3 text-sm">{t('siem.platform_help')}</p>}
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                {(list.data ?? []).length === 0 ? <EmptyState icon={RadioTower} title={t('siem.empty')} description={t('siem.empty_help')} /> : (
                    <ul className="grid gap-3 lg:grid-cols-2">
                        {(list.data ?? []).map((d) => (
                            <li key={d.id} className="space-y-2 rounded-md border p-4">
                                <div className="flex flex-wrap items-center gap-2">
                                    <span className="font-medium">{d.name}</span>
                                    <StatusBadge tone={STATE_TONE[d.status.state]} pulse={d.status.state === 'failing'}>{t(`siem.state.${d.status.state}`)}</StatusBadge>
                                    <span className="ml-auto text-xs text-muted-foreground">{t(`siem.transport.${d.transport}`)} · {t(`siem.format.${d.format}`)}</span>
                                </div>
                                <div className="break-all font-mono text-xs text-muted-foreground">{d.transport === 'https' ? d.url : `${d.host}:${d.port}`}</div>
                                <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-xs sm:grid-cols-4">
                                    <div><dt className="text-muted-foreground">{t('siem.queued')}</dt><dd className="tabular-nums">{nf.format(d.status.queued)}</dd></div>
                                    <div><dt className="text-muted-foreground">{t('siem.sent')}</dt><dd className="tabular-nums">{nf.format(d.status.sent_total)}</dd></div>
                                    <div><dt className="text-muted-foreground">{t('siem.dropped')}</dt><dd className="tabular-nums">{nf.format(d.status.dropped_total)}</dd></div>
                                    <div><dt className="text-muted-foreground">{t('siem.rejected')}</dt><dd className="tabular-nums">{nf.format(d.status.rejected_total)}</dd></div>
                                    <div className="col-span-2"><dt className="text-muted-foreground">{t('siem.last_success')}</dt><dd>{fmt(d.status.last_success_at)}</dd></div>
                                    <div className="col-span-2"><dt className="text-muted-foreground">{t('siem.oldest')}</dt><dd>{fmt(d.status.oldest_queued_at)}</dd></div>
                                </dl>
                                {d.status.last_error && (
                                    <p className="break-words rounded bg-status-critical/10 p-2 text-xs"><strong>{t('siem.last_error')}</strong> ({fmt(d.status.last_error_at)}): {d.status.last_error}</p>
                                )}
                                {d.status.consecutive_failures > 0 && <p className="text-xs text-muted-foreground">{t('siem.next_attempt', { time: fmt(d.status.next_attempt_at) })}</p>}
                                <p className="text-xs text-muted-foreground">
                                    {d.categories.length ? d.categories.map((c) => t(`siem.cat.${c}`)).join(', ') : t('siem.all_categories')} · {t('siem.min_severity_short', { n: d.min_severity })}
                                </p>
                                <div className="flex flex-wrap gap-2">
                                    <Button size="sm" variant="outline" onClick={() => test.mutate(d)} disabled={test.isPending}><Send className="mr-1 size-4" aria-hidden />{t('siem.test')}</Button>
                                    {d.status.queued > 0 && <Button size="sm" variant="outline" onClick={() => retry.mutate(d)} disabled={retry.isPending}><RefreshCw className="mr-1 size-4" aria-hidden />{t('siem.retry')}</Button>}
                                    <Button size="sm" variant="outline" onClick={() => toggle.mutate(d)}>{d.enabled ? t('siem.disable') : t('siem.enable')}</Button>
                                    <Button size="sm" variant="ghost" aria-label={t('common.edit')} onClick={() => setEditing(d)}><Pencil className="size-4" aria-hidden /></Button>
                                    <Button size="sm" variant="ghost" aria-label={t('common.delete')} onClick={() => setDeleting(d)}><Trash2 className="size-4" aria-hidden /></Button>
                                </div>
                            </li>
                        ))}
                    </ul>
                )}
            </QueryState>
            {meta.data && (
                <details className="rounded-md border p-4 text-sm">
                    <summary className="cursor-pointer font-medium">{t('siem.mapping')}</summary>
                    <p className="my-2 text-xs text-muted-foreground">{t('siem.mapping_help')}</p>
                    <div className="space-y-2">
                        {Object.entries(meta.data.examples).map(([k, v]) => (
                            <div key={k}><div className="text-xs font-medium">{t(`siem.format.${k}`, { defaultValue: k })}</div>
                                <pre className="overflow-x-auto whitespace-pre-wrap break-all rounded bg-muted p-2 text-xs">{v}</pre></div>
                        ))}
                    </div>
                </details>
            )}
            {editing && meta.data && (
                <DestinationDialog key={editing === 'new' ? 'new' : editing.id} dest={editing === 'new' ? null : editing} categories={meta.data.categories}
                    onClose={() => setEditing(null)} onSave={async (body, id) => { await siemApi.save(scopeOrg, platform, body, id); invalidate(); setEditing(null); toast.success(t('common.saved')); }} />
            )}
            <ConfirmDialog open={!!deleting} title={t('siem.delete_title')} description={t('siem.delete_help', { name: deleting?.name ?? '' })} destructive
                confirmLabel={t('common.delete')} onCancel={() => setDeleting(null)} onConfirm={() => { if (deleting) remove.mutate(deleting); setDeleting(null); }} />
        </div>
    );
}

function DestinationDialog({ dest, categories, onClose, onSave }: {
    dest: Destination | null; categories: string[]; onClose: () => void; onSave: (body: DestinationInput, id?: number) => Promise<void>;
}) {
    const { t } = useTranslation();
    const [f, setF] = useState<DestinationInput>(() => dest ? {
        name: dest.name, transport: dest.transport, format: dest.format, host: dest.host, port: dest.port, url: dest.url, framing: dest.framing,
        tls_ca_pem: dest.tls_ca_pem, tls_server_name: dest.tls_server_name, auth_header: dest.auth_header, categories: dest.categories,
        min_severity: dest.min_severity, batch_size: dest.batch_size, max_queue: dest.max_queue, options: dest.options, enabled: dest.enabled,
    } : { name: '', transport: 'syslog_tls', format: 'rfc5424', host: '', port: 6514, framing: 'octet', categories: [], min_severity: 0, batch_size: 200, max_queue: 100000, options: {} });
    const [secret, setSecret] = useState('');
    const [saving, setSaving] = useState(false);
    const set = <K extends keyof DestinationInput>(k: K, v: DestinationInput[K]) => setF((s) => ({ ...s, [k]: v }));
    const syslog = f.transport !== 'https';
    // A change of transport keeps the format valid for it and proposes its port.
    const setTransport = (tr: Transport) => setF((s) => {
        const ok: Format[] = tr === 'https' ? ['json_lines', 'splunk_hec', 'elastic_bulk'] : ['rfc5424', 'cef', 'leef', 'json'];
        const format = s.format && ok.includes(s.format) ? s.format : ok[0];
        return { ...s, transport: tr, format, port: tr === 'syslog_tls' ? 6514 : tr === 'https' ? 0 : 514 };
    });
    const submit = async () => {
        setSaving(true);
        const body: DestinationInput = { ...f };
        if (secret) body.auth_value = secret;
        try {
            await onSave(body, dest?.id);
        } catch (e) {
            showApiError(e, t('siem.save_failed'));
        } finally {
            setSaving(false);
        }
    };
    const cats = f.categories ?? [];
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-h-[90vh] max-w-2xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{dest ? t('siem.edit') : t('siem.new')}</DialogTitle>
                    <DialogDescription>{t('siem.dialog_help')}</DialogDescription>
                </DialogHeader>
                <form id="siem-dest" className="grid gap-3 md:grid-cols-2" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
                    <div className="space-y-1 md:col-span-2">
                        <Label htmlFor="sd-name">{t('siem.name')}</Label>
                        <Input id="sd-name" required value={f.name ?? ''} onChange={(e) => set('name', e.target.value)} placeholder="QRadar SOC" />
                    </div>
                    <div className="space-y-1">
                        <Label htmlFor="sd-tr">{t('siem.transport_label')}</Label>
                        <NativeSelect id="sd-tr" className="w-full" value={f.transport} onChange={(e) => setTransport(e.target.value as Transport)}>
                            {(['syslog_tls', 'syslog_tcp', 'syslog_udp', 'https'] as Transport[]).map((v) => <option key={v} value={v}>{t(`siem.transport.${v}`)}</option>)}
                        </NativeSelect>
                    </div>
                    <div className="space-y-1">
                        <Label htmlFor="sd-fmt">{t('siem.format_label')}</Label>
                        <NativeSelect id="sd-fmt" className="w-full" value={f.format} onChange={(e) => set('format', e.target.value as Format)}>
                            {(syslog ? ['rfc5424', 'cef', 'leef', 'json'] : ['json_lines', 'splunk_hec', 'elastic_bulk']).map((v) => <option key={v} value={v}>{t(`siem.format.${v}`)}</option>)}
                        </NativeSelect>
                    </div>
                    {syslog ? (<>
                        <div className="space-y-1">
                            <Label htmlFor="sd-host">{t('siem.host')}</Label>
                            <Input id="sd-host" required value={f.host ?? ''} onChange={(e) => set('host', e.target.value)} placeholder="siem.example.com" />
                        </div>
                        <div className="space-y-1">
                            <Label htmlFor="sd-port">{t('siem.port')}</Label>
                            <Input id="sd-port" type="number" min={1} max={65535} value={f.port ?? ''} onChange={(e) => set('port', Number(e.target.value))} />
                        </div>
                        {f.transport !== 'syslog_udp' && (
                            <div className="space-y-1">
                                <Label htmlFor="sd-fr">{t('siem.framing')}</Label>
                                <NativeSelect id="sd-fr" className="w-full" value={f.framing} onChange={(e) => set('framing', e.target.value as 'octet' | 'lf')}>
                                    <option value="octet">{t('siem.framing_octet')}</option><option value="lf">{t('siem.framing_lf')}</option>
                                </NativeSelect>
                            </div>
                        )}
                    </>) : (<>
                        <div className="space-y-1 md:col-span-2">
                            <Label htmlFor="sd-url">URL</Label>
                            <Input id="sd-url" required value={f.url ?? ''} onChange={(e) => set('url', e.target.value)}
                                placeholder={f.format === 'splunk_hec' ? 'https://splunk.example:8088/services/collector/event' : f.format === 'elastic_bulk' ? 'https://elastic.example:9200/_bulk' : 'https://siem.example/ingest'} />
                        </div>
                        <div className="space-y-1">
                            <Label htmlFor="sd-ah">{t('siem.auth_header')}</Label>
                            <Input id="sd-ah" value={f.auth_header ?? ''} onChange={(e) => set('auth_header', e.target.value)} placeholder="Authorization" />
                        </div>
                        <div className="space-y-1">
                            <Label htmlFor="sd-av">{t('siem.auth_value')}</Label>
                            <Input id="sd-av" type="password" autoComplete="new-password" value={secret} onChange={(e) => setSecret(e.target.value)}
                                placeholder={dest?.has_auth ? t('siem.auth_kept') : f.format === 'elastic_bulk' ? 'ApiKey …' : f.format === 'splunk_hec' ? 'HEC token' : 'Bearer …'} />
                        </div>
                        {(f.format === 'elastic_bulk' || f.format === 'splunk_hec') && (
                            <div className="space-y-1">
                                <Label htmlFor="sd-idx">{t('siem.index')}</Label>
                                <Input id="sd-idx" value={f.options?.index ?? ''} onChange={(e) => set('options', { ...f.options, index: e.target.value })} placeholder="openedge-security" />
                            </div>
                        )}
                    </>)}
                    {f.transport !== 'syslog_udp' && f.transport !== 'syslog_tcp' && (<>
                        <div className="space-y-1 md:col-span-2">
                            <div className="flex items-center gap-1"><Label htmlFor="sd-ca">{t('siem.ca')}</Label><InfoTip>{t('siem.ca_help')}</InfoTip></div>
                            <Textarea id="sd-ca" rows={3} className="font-mono text-xs" value={f.tls_ca_pem ?? ''} onChange={(e) => set('tls_ca_pem', e.target.value)}
                                placeholder="-----BEGIN CERTIFICATE-----" />
                        </div>
                        <div className="space-y-1">
                            <Label htmlFor="sd-sni">{t('siem.server_name')}</Label>
                            <Input id="sd-sni" value={f.tls_server_name ?? ''} onChange={(e) => set('tls_server_name', e.target.value)} />
                        </div>
                    </>)}
                    <fieldset className="space-y-2 md:col-span-2">
                        <legend className="text-sm font-medium">{t('siem.categories')}</legend>
                        <div className="flex flex-wrap gap-3">
                            {categories.map((c) => (
                                <label key={c} className="flex items-center gap-1.5 text-sm">
                                    <input type="checkbox" checked={cats.includes(c)} onChange={() => set('categories', cats.includes(c) ? cats.filter((x) => x !== c) : [...cats, c])} />
                                    {t(`siem.cat.${c}`)}
                                </label>
                            ))}
                        </div>
                        <p className="text-xs text-muted-foreground">{t('siem.categories_help')}</p>
                    </fieldset>
                    <div className="space-y-1">
                        <div className="flex items-center gap-1"><Label htmlFor="sd-sev">{t('siem.min_severity')}</Label><InfoTip>{t('siem.severity_help')}</InfoTip></div>
                        <Input id="sd-sev" type="number" min={0} max={10} value={f.min_severity ?? 0} onChange={(e) => set('min_severity', Number(e.target.value))} />
                    </div>
                    <div className="space-y-1">
                        <Label htmlFor="sd-batch">{t('siem.batch')}</Label>
                        <Input id="sd-batch" type="number" min={1} max={5000} value={f.batch_size ?? 200} onChange={(e) => set('batch_size', Number(e.target.value))} />
                    </div>
                    <div className="space-y-1">
                        <div className="flex items-center gap-1"><Label htmlFor="sd-q">{t('siem.max_queue')}</Label><InfoTip>{t('siem.max_queue_help')}</InfoTip></div>
                        <Input id="sd-q" type="number" min={100} value={f.max_queue ?? 100000} onChange={(e) => set('max_queue', Number(e.target.value))} />
                    </div>
                    {syslog && (
                        <div className="space-y-1">
                            <Label htmlFor="sd-hn">{t('siem.hostname')}</Label>
                            <Input id="sd-hn" value={f.options?.hostname ?? ''} onChange={(e) => set('options', { ...f.options, hostname: e.target.value })} placeholder="openedge" />
                        </div>
                    )}
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="siem-dest" disabled={saving}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
