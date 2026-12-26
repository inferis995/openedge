import { useState, type ChangeEvent } from 'react';
import { toast } from 'sonner';
import { useTranslation } from 'react-i18next';

import { systemApi, type GlobalSettings } from '@/api/system';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { showApiError } from '@/lib/api-error-handler';

const influxForm = (s?: GlobalSettings) => ({
    influx_enabled: s?.influx_enabled ?? 'false',
    influx_url: s?.influx_url ?? '',
    influx_token: s?.influx_token ?? '',
    influx_org: s?.influx_org ?? '',
    influx_bucket: s?.influx_bucket ?? '',
    influx_batch_size: s?.influx_batch_size ?? '500',
    influx_flush_interval: s?.influx_flush_interval ?? '10',
});

/** The InfluxDB v2 export, saved as a whole; checked as you type. */
export const InfluxDBSettings = ({ initial, onSaved }: { initial?: GlobalSettings; onSaved: () => void }) => {
    const { t } = useTranslation();
    const [form, setForm] = useState(() => influxForm(initial));
    const [saving, setSaving] = useState(false);

    // Reload the form whenever fresh settings arrive (adjusted during render).
    const [prevInitial, setPrevInitial] = useState(initial);
    if (initial !== prevInitial) {
        setPrevInitial(initial);
        if (initial) setForm(influxForm(initial));
    }

    const set = (k: keyof ReturnType<typeof influxForm>) => (e: ChangeEvent<HTMLInputElement>) => setForm((f) => ({ ...f, [k]: e.target.value }));
    const enabled = form.influx_enabled === 'true';
    const positive = (v: string) => Number.isInteger(Number(v)) && Number(v) >= 1;
    const errors = {
        url: enabled && !/^https?:\/\/[^\s/]+/i.test(form.influx_url.trim()) ? t('settingsUx.influx.err_url') : undefined,
        org: enabled && !form.influx_org.trim() ? t('settingsUx.influx.err_required') : undefined,
        bucket: enabled && !form.influx_bucket.trim() ? t('settingsUx.influx.err_required') : undefined,
        batch: !positive(form.influx_batch_size) ? t('settingsUx.influx.err_positive') : undefined,
        flush: !positive(form.influx_flush_interval) ? t('settingsUx.influx.err_positive') : undefined,
    };
    const valid = Object.values(errors).every((e) => !e);
    const dirty = JSON.stringify(form) !== JSON.stringify(influxForm(initial));

    const save = async () => {
        if (!valid) return;
        setSaving(true);
        try {
            await systemApi.updateSettings({
                integrations: {
                    influx_enabled: form.influx_enabled,
                    influx_url: form.influx_url.trim(),
                    influx_token: form.influx_token,
                    influx_org: form.influx_org.trim(),
                    influx_bucket: form.influx_bucket.trim(),
                    influx_batch_size: form.influx_batch_size,
                    influx_flush_interval: form.influx_flush_interval,
                },
            });
            toast.success(t('settingsUx.influx.saved'));
            onSaved();
        } catch (e) {
            showApiError(e, t('systemPage.influx_save_failed'));
        } finally {
            setSaving(false);
        }
    };

    const err = (m?: string) => m ? <p className="mt-1 text-xs font-medium text-status-critical" role="alert">{m}</p> : null;

    return (
        <div className="space-y-6">
            <SettingsCard title={t('systemPage.influx_title')} description={t('systemPage.influx_desc')}
                footer={<SaveBar className="w-full" dirty={dirty} valid={valid} saving={saving}
                    onSave={() => void save()} onReset={() => setForm(influxForm(initial))} />}>
                <div className="divide-y">
                    <SettingsField id="influx-enabled" label={t('systemPage.influx_enable')} help={t('settingsUx.influx.enable_help')}>
                        <Switch id="influx-enabled" checked={enabled}
                            onCheckedChange={(v) => setForm((f) => ({ ...f, influx_enabled: v ? 'true' : 'false' }))} />
                    </SettingsField>
                    <SettingsField id="influx-url" label={t('systemPage.influx_url')} help={t('settingsUx.influx.url_help')}>
                        <Input id="influx-url" placeholder="https://influxdb.example.com:8086" value={form.influx_url}
                            onChange={set('influx_url')} aria-invalid={!!errors.url} />
                        {err(errors.url)}
                    </SettingsField>
                    <SettingsField id="influx-token" label={t('systemPage.influx_token')} help={t('settingsUx.influx.token_help')}>
                        <PasswordInput id="influx-token" autoComplete="new-password" placeholder={t('systemPage.influx_token_ph')}
                            value={form.influx_token} onChange={set('influx_token')} />
                    </SettingsField>
                    <SettingsField id="influx-org" label={t('common.organization')} help={t('settingsUx.influx.org_help')}>
                        <Input id="influx-org" placeholder="my-org" value={form.influx_org} onChange={set('influx_org')} aria-invalid={!!errors.org} />
                        {err(errors.org)}
                    </SettingsField>
                    <SettingsField id="influx-bucket" label={t('systemPage.influx_bucket')} help={t('settingsUx.influx.bucket_help')}>
                        <Input id="influx-bucket" placeholder="openedge" value={form.influx_bucket} onChange={set('influx_bucket')} aria-invalid={!!errors.bucket} />
                        {err(errors.bucket)}
                    </SettingsField>
                    <SettingsField id="influx-batch" label={t('systemPage.influx_batch')} help={t('settingsUx.influx.batch_help')}>
                        <Input id="influx-batch" type="number" min={1} placeholder="500" className="max-w-[10rem]"
                            value={form.influx_batch_size} onChange={set('influx_batch_size')} aria-invalid={!!errors.batch} />
                        {err(errors.batch)}
                    </SettingsField>
                    <SettingsField id="influx-flush" label={t('systemPage.influx_flush')} help={t('settingsUx.influx.flush_help')}>
                        <Input id="influx-flush" type="number" min={1} placeholder="10" className="max-w-[10rem]"
                            value={form.influx_flush_interval} onChange={set('influx_flush_interval')} aria-invalid={!!errors.flush} />
                        {err(errors.flush)}
                    </SettingsField>
                </div>
            </SettingsCard>

            <SettingsCard title={t('settingsUx.influx.format_title')} description={t('settingsUx.influx.format_desc')}>
                <DetailList>
                    <DetailItem label={t('systemPage.influx_measurement')}><code className="font-mono">openedge_tag</code></DetailItem>
                    <DetailItem label={t('systemPage.influx_tags')}><code className="font-mono">tag_id, org_id, alias</code></DetailItem>
                    <DetailItem label={t('systemPage.influx_fields')}><code className="font-mono">value, quality</code></DetailItem>
                    <DetailItem label={t('systemPage.influx_precision')}>{t('systemPage.influx_ns')}</DetailItem>
                </DetailList>
            </SettingsCard>
        </div>
    );
};
