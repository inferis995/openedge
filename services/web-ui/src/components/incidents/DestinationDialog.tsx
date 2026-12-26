import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { Destination, DestinationInput, Format, Transport } from '@/api/siem';
import { InfoField } from '@/components/incidents/common';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';

const TRANSPORTS: Transport[] = ['syslog_tls', 'syslog_tcp', 'syslog_udp', 'https'];
const SYSLOG_FORMATS: Format[] = ['rfc5424', 'cef', 'leef', 'json'];
const HTTP_FORMATS: Format[] = ['json_lines', 'splunk_hec', 'elastic_bulk'];
const URL_EXAMPLE: Partial<Record<Format, string>> = { splunk_hec: 'https://splunk.example:8088/services/collector/event', elastic_bulk: 'https://elastic.example:9200/_bulk' };
const KEY_EXAMPLE: Partial<Record<Format, string>> = { splunk_hec: 'HEC token', elastic_bulk: 'ApiKey …' };

function Part({ title, children }: { title: string; children: ReactNode }) {
    return (
        <section className="space-y-3 border-t pt-4 first:border-t-0 first:pt-0">
            <h3 className="text-sm font-semibold">{title}</h3>
            <div className="grid gap-4 sm:grid-cols-2">{children}</div>
        </section>
    );
}

/** Where a SIEM listens, in which format it reads, and which events it gets. */
export function DestinationDialog({ dest, categories, onClose, onSave }: {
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
        const ok = tr === 'https' ? HTTP_FORMATS : SYSLOG_FORMATS;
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
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{dest ? t('siem.edit') : t('siem.new')}</DialogTitle>
                    <DialogDescription>{t('siem.dialog_help')}</DialogDescription>
                </DialogHeader>
                <form id="siem-dest" className="space-y-5" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
                    <Part title={t('siem.part_where')}>
                        <Field label={t('siem.name')} htmlFor="sd-name" className="sm:col-span-2">
                            <Input id="sd-name" required value={f.name ?? ''} onChange={(e) => set('name', e.target.value)} placeholder="QRadar SOC" />
                        </Field>
                        <Field label={t('siem.transport_label')} htmlFor="sd-tr">
                            <NativeSelect id="sd-tr" className="w-full" value={f.transport} onChange={(e) => setTransport(e.target.value as Transport)}>
                                {TRANSPORTS.map((v) => <option key={v} value={v}>{t(`siem.transport.${v}`)}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('siem.format_label')} htmlFor="sd-fmt">
                            <NativeSelect id="sd-fmt" className="w-full" value={f.format} onChange={(e) => set('format', e.target.value as Format)}>
                                {(syslog ? SYSLOG_FORMATS : HTTP_FORMATS).map((v) => <option key={v} value={v}>{t(`siem.format.${v}`)}</option>)}
                            </NativeSelect>
                        </Field>
                        {syslog ? (<>
                            <div className="grid grid-cols-[minmax(0,1fr)_6.5rem] gap-4 sm:col-span-2">
                                <Field label={t('siem.host')} htmlFor="sd-host">
                                    <Input id="sd-host" required value={f.host ?? ''} onChange={(e) => set('host', e.target.value)} placeholder="siem.example.com" />
                                </Field>
                                <Field label={t('siem.port')} htmlFor="sd-port">
                                    <Input id="sd-port" type="number" min={1} max={65535} value={f.port ?? ''} onChange={(e) => set('port', Number(e.target.value))} />
                                </Field>
                            </div>
                            <Field label={t('siem.hostname')} htmlFor="sd-hn" optional>
                                <Input id="sd-hn" value={f.options?.hostname ?? ''} onChange={(e) => set('options', { ...f.options, hostname: e.target.value })} placeholder="openedge" />
                            </Field>
                            {f.transport !== 'syslog_udp' && (
                                <Field label={t('siem.framing')} htmlFor="sd-fr">
                                    <NativeSelect id="sd-fr" className="w-full" value={f.framing} onChange={(e) => set('framing', e.target.value as 'octet' | 'lf')}>
                                        <option value="octet">{t('siem.framing_octet')}</option><option value="lf">{t('siem.framing_lf')}</option>
                                    </NativeSelect>
                                </Field>
                            )}
                        </>) : (<>
                            <Field label="URL" htmlFor="sd-url" className="sm:col-span-2">
                                <Input id="sd-url" required value={f.url ?? ''} onChange={(e) => set('url', e.target.value)} placeholder={(f.format && URL_EXAMPLE[f.format]) ?? 'https://siem.example/ingest'} />
                            </Field>
                            {(f.format === 'elastic_bulk' || f.format === 'splunk_hec') && (
                                <Field label={t('siem.index')} htmlFor="sd-idx">
                                    <Input id="sd-idx" value={f.options?.index ?? ''} onChange={(e) => set('options', { ...f.options, index: e.target.value })} placeholder="openedge-security" />
                                </Field>
                            )}
                        </>)}
                    </Part>
                    {!syslog && (
                        <Part title={t('siem.part_auth')}>
                            <Field label={t('siem.auth_header')} htmlFor="sd-ah">
                                <Input id="sd-ah" value={f.auth_header ?? ''} onChange={(e) => set('auth_header', e.target.value)} placeholder="Authorization" />
                            </Field>
                            <Field label={t('siem.auth_value')} htmlFor="sd-av" hint={dest?.has_auth ? t('siem.auth_kept') : undefined}>
                                <PasswordInput id="sd-av" autoComplete="new-password" value={secret} onChange={(e) => setSecret(e.target.value)}
                                    placeholder={dest?.has_auth ? undefined : (f.format && KEY_EXAMPLE[f.format]) ?? 'Bearer …'} />
                            </Field>
                        </Part>
                    )}
                    {f.transport !== 'syslog_udp' && f.transport !== 'syslog_tcp' && (
                        <Part title={t('siem.part_tls')}>
                            <InfoField id="sd-ca" label={t('siem.ca')} help={t('siem.ca_help')} className="sm:col-span-2">
                                <Textarea id="sd-ca" rows={3} className="font-mono text-xs" value={f.tls_ca_pem ?? ''} onChange={(e) => set('tls_ca_pem', e.target.value)} placeholder="-----BEGIN CERTIFICATE-----" />
                            </InfoField>
                            <Field label={t('siem.server_name')} htmlFor="sd-sni" optional>
                                <Input id="sd-sni" value={f.tls_server_name ?? ''} onChange={(e) => set('tls_server_name', e.target.value)} />
                            </Field>
                        </Part>
                    )}
                    <Part title={t('siem.part_what')}>
                        <fieldset className="min-w-0 space-y-2 sm:col-span-2">
                            <legend className="text-sm font-medium">{t('siem.categories')}</legend>
                            <div className="grid grid-cols-2 gap-x-4 gap-y-2 pt-1 sm:grid-cols-3">
                                {categories.map((c) => (
                                    <label key={c} className="flex items-center gap-2 text-sm">
                                        <Checkbox checked={cats.includes(c)} onCheckedChange={() => set('categories', cats.includes(c) ? cats.filter((x) => x !== c) : [...cats, c])} />{t(`siem.cat.${c}`)}
                                    </label>
                                ))}
                            </div>
                            <p className="text-xs text-muted-foreground">{t('siem.categories_help')}</p>
                        </fieldset>
                        <div className="grid gap-4 sm:col-span-2 sm:grid-cols-3">
                            <InfoField id="sd-sev" label={t('siem.min_severity')} help={t('siem.severity_help')}>
                                <Input id="sd-sev" type="number" min={0} max={10} value={f.min_severity ?? 0} onChange={(e) => set('min_severity', Number(e.target.value))} />
                            </InfoField>
                            <Field label={t('siem.batch')} htmlFor="sd-batch">
                                <Input id="sd-batch" type="number" min={1} max={5000} value={f.batch_size ?? 200} onChange={(e) => set('batch_size', Number(e.target.value))} />
                            </Field>
                            <InfoField id="sd-q" label={t('siem.max_queue')} help={t('siem.max_queue_help')}>
                                <Input id="sd-q" type="number" min={100} value={f.max_queue ?? 100000} onChange={(e) => set('max_queue', Number(e.target.value))} />
                            </InfoField>
                        </div>
                    </Part>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="siem-dest" disabled={saving}>{t('siem.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
