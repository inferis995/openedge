import { useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { healthApi } from '@/api/health';
import { systemApi, type GlobalSettings } from '@/api/system';
import MqttMaintenancePanel from '@/components/MqttMaintenancePanel';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { ChoiceList } from '@/components/system/ChoiceList';
import MqttConnectGuide from '@/components/system/MqttConnectGuide';
import MqttProbeButton from '@/components/system/MqttProbeButton';
import { OrgChecks } from '@/components/system/OrgChecks';
import { useCardForm, useSaveSettings } from '@/components/system/useSystemSettings';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { formatVersion, UI_COMMIT, UI_VERSION } from '@/lib/version';
import { useAuthStore } from '@/stores/useAuthStore';

interface CardProps {
    settings: GlobalSettings;
    onSaved: () => void | Promise<void>;
}

const intOr = (v: string | undefined, fallback: number) => {
    const n = parseInt(v ?? '', 10);
    return Number.isNaN(n) ? fallback : n;
};
const orgIds = (v?: string) => (v ?? '').split(',').map(Number).filter((n) => n > 0);
const isPort = (v: string) => /^\d+$/.test(v) && Number(v) >= 1 && Number(v) <= 65535;

const Problem = ({ children }: { children?: ReactNode }) =>
    children ? <p role="alert" className="mt-1 text-xs font-medium text-status-critical">{children}</p> : null;

const Unit = ({ unit, children }: { unit: string; children: ReactNode }) => (
    <div className="flex items-center gap-2">{children}<span className="text-sm text-muted-foreground">{unit}</span></div>
);

/** Address and port of a broker, on one line as they are written. */
function HostPort({ id, host, port, placeholder, onHost, onPort, hostError, portError }: {
    id: string; host: string; port: string; placeholder: string;
    onHost: (v: string) => void; onPort: (v: string) => void; hostError?: string; portError?: string;
}) {
    const { t } = useTranslation();
    return (
        <>
            <div className="flex gap-2">
                <Input id={id} value={host} onChange={(e) => onHost(e.target.value)} placeholder={placeholder}
                    className="min-w-0 flex-1 font-mono" aria-invalid={!!hostError} />
                <Input type="number" min={1} max={65535} value={port} onChange={(e) => onPort(e.target.value)} placeholder="1883"
                    aria-label={t('systemPage.port')} title={t('systemPage.port')} className="w-24 shrink-0" aria-invalid={!!portError} />
            </div>
            <Problem>{hostError ?? portError}</Problem>
        </>
    );
}

/** The broker the platform uses: its own, or the plant's. */
function BrokerCard({ settings: s, onSaved }: CardProps) {
    const { t } = useTranslation();
    const { form, set, dirty, reset } = useCardForm({
        mode: s.mqtt_broker_mode || 'internal',
        host: s.mqtt_external_host ?? '',
        port: String(intOr(s.mqtt_external_port, 1883)),
        username: s.mqtt_username ?? '',
        password: s.mqtt_password ?? '',
        clientId: s.mqtt_client_id || 'industrial-edge',
    });
    const { saving, save } = useSaveSettings(onSaved);
    const external = form.mode === 'external';
    const hostError = external && !form.host.trim() ? t('systemPage.err_host') : undefined;
    const portError = external && !isPort(form.port) ? t('systemPage.err_port') : undefined;

    const submit = async () => {
        const ok = await save({
            mqtt_broker_mode: form.mode,
            ...(external ? {
                mqtt_external_host: form.host.trim(),
                mqtt_external_port: Number(form.port),
                mqtt_username: form.username,
                mqtt_password: form.password,
                mqtt_client_id: form.clientId,
            } : {}),
        }, t('systemPage.broker_saved'));
        // Stored now, and never sent back: an empty field keeps it.
        if (ok) set({ password: '' });
    };

    return (
        <SettingsCard title={t('systemPage.broker_title')} description={t('systemPage.broker_desc')}
            footer={<SaveBar className="w-full" dirty={dirty} valid={!hostError && !portError} saving={saving} onSave={() => void submit()} onReset={reset} />}>
            <ChoiceList value={form.mode} onValueChange={(mode) => set({ mode })} label={t('systemPage.broker_title')} options={[
                { value: 'internal', label: t('systemPage.broker_internal'), description: t('systemPage.broker_internal_desc') },
                { value: 'external', label: t('systemPage.broker_external'), description: t('systemPage.broker_external_desc') },
            ]} />
            {external && (
                <div className="mt-4 divide-y border-t [&>*:first-child]:pt-4">
                    <SettingsField id="ext-host" label={t('systemPage.address')}>
                        <HostPort id="ext-host" host={form.host} port={form.port} placeholder="192.168.1.100"
                            onHost={(host) => set({ host })} onPort={(port) => set({ port })} hostError={hostError} portError={portError} />
                    </SettingsField>
                    <SettingsField id="ext-user" label={t('systemPage.username')} help={t('systemPage.auth_help')}>
                        <Input id="ext-user" value={form.username} onChange={(e) => set({ username: e.target.value })} autoComplete="off" className="max-w-xs" />
                    </SettingsField>
                    <SettingsField id="ext-password" label={t('systemPage.password')} help={t('systemPage.password_kept')}>
                        <div className="max-w-xs"><PasswordInput id="ext-password" value={form.password} onChange={(e) => set({ password: e.target.value })} autoComplete="new-password" /></div>
                    </SettingsField>
                    <SettingsField id="ext-client" label={t('systemPage.client_id')} help={t('systemPage.client_id_hint')}>
                        <Input id="ext-client" value={form.clientId} onChange={(e) => set({ clientId: e.target.value })} placeholder="industrial-edge" className="max-w-xs font-mono" />
                    </SettingsField>
                    <div className="pt-4">
                        <MqttProbeButton target="external" host={form.host} port={Number(form.port)} username={form.username} password={form.password} />
                    </div>
                </div>
            )}
        </SettingsCard>
    );
}

const HEARTBEATS = [10, 30, 60, 120, 300];

/** In which form, and how often, the drivers send the values. */
function PublishCard({ settings: s, onSaved }: CardProps) {
    const { t } = useTranslation();
    const deadband = parseFloat(s.rbe_deadband_percent);
    const saved = {
        mode: s.publish_mode || 'dual',
        heartbeat: intOr(s.rbe_heartbeat_seconds, 60),
        deadband: String(Number.isNaN(deadband) ? 0.5 : deadband),
    };
    const { form, set, dirty, reset } = useCardForm(saved);
    const { saving, save } = useSaveSettings(onSaved);
    const [republishing, setRepublishing] = useState(false);
    const [republished, setRepublished] = useState<string | null>(null);

    const band = Number(form.deadband);
    const bandError = form.deadband.trim() !== '' && (form.deadband === saved.deadband || (band >= 0 && band <= 5)) ? undefined : t('systemPage.err_deadband');
    const every = (n: number) => {
        if (n === -1) return t('systemPage.on_change');
        if (n === 0) return t('systemPage.realtime');
        return n % 60 === 0 ? t('systemPage.every_min', { count: n / 60 }) : t('systemPage.every_s', { count: n });
    };
    const heartbeats = HEARTBEATS.includes(saved.heartbeat) || saved.heartbeat <= 0 ? HEARTBEATS : [...HEARTBEATS, saved.heartbeat].sort((a, b) => a - b);

    const republish = async () => {
        setRepublishing(true);
        setRepublished(null);
        try {
            const r = await systemApi.republishRetained();
            setRepublished(t('systemPage.republish_done', { published: r.published, skipped: r.skipped, failed: r.failed }));
        } catch {
            setRepublished(t('systemPage.republish_fail'));
        } finally {
            setRepublishing(false);
        }
    };

    return (
        <SettingsCard title={t('systemPage.publish_title')} description={t('systemPage.publish_desc')}
            footer={<SaveBar className="w-full" dirty={dirty} valid={!bandError} saving={saving} onReset={reset}
                onSave={() => void save({
                    publish_mode: form.mode,
                    retain_last_values: s.retain_last_values === undefined || s.retain_last_values === 'true',
                    rbe_heartbeat_seconds: form.heartbeat,
                    rbe_deadband_percent: band,
                }, t('systemPage.publish_saved'))} />}>
            <ChoiceList value={form.mode} onValueChange={(mode) => set({ mode })} label={t('systemPage.publish_title')} options={[
                { value: 'dual', label: t('systemPage.mode_dual'), description: t('systemPage.mode_dual_desc') },
                { value: 'sparkplug_only', label: t('systemPage.mode_sparkplug'), description: t('systemPage.mode_sparkplug_desc') },
                { value: 'legacy_only', label: t('systemPage.mode_legacy'), description: t('systemPage.mode_legacy_desc') },
            ]} />
            <div className="mt-4 divide-y border-t [&>*:first-child]:pt-4">
                <SettingsField id="rbe-heartbeat" label={t('systemPage.heartbeat')}
                    help={form.heartbeat === -1 ? t('systemPage.hb_on_change') : form.heartbeat === 0 ? t('systemPage.hb_realtime') : t('systemPage.hb_interval')}>
                    <NativeSelect id="rbe-heartbeat" value={String(form.heartbeat)} onChange={(e) => set({ heartbeat: Number(e.target.value) })} className="w-full max-w-xs">
                        {[0, -1, ...heartbeats].map((n) => <option key={n} value={String(n)}>{every(n)}</option>)}
                    </NativeSelect>
                </SettingsField>
                <SettingsField id="rbe-deadband" label={t('systemPage.deadband')} help={t('systemPage.deadband_hint')}>
                    <Unit unit="%">
                        <Input id="rbe-deadband" type="number" min={0} max={5} step={0.1} value={form.deadband} className="w-24"
                            onChange={(e) => set({ deadband: e.target.value })} aria-invalid={!!bandError} />
                    </Unit>
                    <Problem>{bandError}</Problem>
                </SettingsField>
                <SettingsField label={t('systemPage.retain_title')} help={t('systemPage.retain_desc')}>
                    <Button type="button" variant="outline" size="sm" disabled={republishing} onClick={() => void republish()}>
                        {republishing ? t('systemPage.republish_busy') : t('systemPage.republish_now')}
                    </Button>
                    {republished && <p role="status" className="mt-2 text-sm text-muted-foreground">{republished}</p>}
                </SettingsField>
            </div>
        </SettingsCard>
    );
}

/** How long a command to a PLC is good for, and who may send one over MQTT. */
function CommandsCard({ settings: s, onSaved }: CardProps) {
    const { t } = useTranslation();
    const { form, set, dirty, reset } = useCardForm({
        maxAge: String(intOr(s.write_command_max_age_seconds, 30)),
        orgs: orgIds(s.mqtt_write_org_ids),
    });
    const { saving, save } = useSaveSettings(onSaved);
    const age = /^\d+$/.test(form.maxAge) ? Number(form.maxAge) : NaN;
    const ageError = age >= 5 && age <= 3600 ? undefined : t('systemPage.err_write_age');
    return (
        <SettingsCard title={t('systemPage.commands_title')} description={t('systemPage.commands_desc')}
            footer={<SaveBar className="w-full" dirty={dirty} valid={!ageError} saving={saving} onReset={reset}
                onSave={() => void save({ write_command_max_age_seconds: age, mqtt_write_org_ids: form.orgs }, t('systemPage.commands_saved'))} />}>
            <div className="divide-y">
                <SettingsField id="write_max_age" label={t('systemPage.write_age')} help={t('systemPage.write_age_hint')}>
                    <Unit unit={t('systemPage.seconds')}>
                        <Input id="write_max_age" type="number" min={5} max={3600} value={form.maxAge} className="w-24"
                            onChange={(e) => set({ maxAge: e.target.value })} aria-invalid={!!ageError} />
                    </Unit>
                    <Problem>{ageError}</Problem>
                </SettingsField>
                <SettingsField label={t('systemPage.mqtt_write_title')}
                    help={<>{t('systemPage.mqtt_write_hint')} <code className="break-all font-mono">sys/write/&#123;org_id&#125;/…</code></>}>
                    <OrgChecks value={form.orgs} onChange={(orgs) => set({ orgs })} />
                    {form.orgs.length === 0 && <p className="mt-2 text-sm text-muted-foreground">{t('systemPage.mqtt_write_none')}</p>}
                </SettingsField>
            </div>
        </SettingsCard>
    );
}

/** Everything the plant publishes, sent on to a broker outside. */
function CloudCard({ settings: s, onSaved }: CardProps) {
    const { t } = useTranslation();
    const { form, set, dirty, reset } = useCardForm({
        enabled: s.cloud_sync_enabled === 'true',
        host: s.cloud_mqtt_host ?? '',
        port: String(intOr(s.cloud_mqtt_port, 1883)),
        username: s.cloud_mqtt_username ?? '',
        password: s.cloud_mqtt_password ?? '',
        // Empty is a choice (no prefix), not a missing value.
        topic: s.cloud_mqtt_topic ?? 'spBv1.0/EdgeNode/',
        orgs: orgIds(s.cloud_write_org_ids),
    });
    const { saving, save } = useSaveSettings(onSaved);
    const hostError = form.enabled && !form.host.trim() ? t('systemPage.err_host') : undefined;
    const portError = isPort(form.port) ? undefined : t('systemPage.err_port');

    const submit = async () => {
        const ok = await save({
            cloud_sync_enabled: form.enabled,
            cloud_mqtt_host: form.host.trim(),
            cloud_mqtt_port: Number(form.port),
            cloud_mqtt_username: form.username,
            cloud_mqtt_password: form.password,
            cloud_mqtt_topic: form.topic,
            cloud_write_org_ids: form.orgs,
        }, t('systemPage.cloud_saved'));
        if (ok) set({ password: '' });
    };

    return (
        <SettingsCard title={<span className="flex items-center gap-2">{t('systemPage.cloud_title')}<Badge variant="outline">Beta</Badge></span>}
            description={t('systemPage.cloud_desc')}
            footer={<SaveBar className="w-full" dirty={dirty} valid={!hostError && !portError} saving={saving} onSave={() => void submit()} onReset={reset} />}>
            <div className="divide-y">
                <SettingsField id="cloud-sync-toggle" label={t('systemPage.cloud_enable')}>
                    <Switch id="cloud-sync-toggle" checked={form.enabled} onCheckedChange={(enabled) => set({ enabled })} />
                </SettingsField>
                <SettingsField id="cloud-host" label={t('systemPage.address')}>
                    <HostPort id="cloud-host" host={form.host} port={form.port} placeholder={t('systemPage.cloud_host_ph')}
                        onHost={(host) => set({ host })} onPort={(port) => set({ port })} hostError={hostError} portError={portError} />
                </SettingsField>
                <SettingsField id="cloud-user" label={t('systemPage.username')} help={t('systemPage.auth_help')}>
                    <Input id="cloud-user" value={form.username} onChange={(e) => set({ username: e.target.value })} autoComplete="off" className="max-w-xs" />
                </SettingsField>
                <SettingsField id="cloud-password" label={t('systemPage.password')} help={t('systemPage.password_kept')}>
                    <div className="max-w-xs"><PasswordInput id="cloud-password" value={form.password} onChange={(e) => set({ password: e.target.value })} autoComplete="new-password" /></div>
                </SettingsField>
                <SettingsField id="cloud-topic" label={t('systemPage.cloud_topic')} help={t('systemPage.cloud_topic_hint')}>
                    <Input id="cloud-topic" value={form.topic} onChange={(e) => set({ topic: e.target.value })} placeholder={t('systemPage.cloud_topic_ph')} className="font-mono" />
                    <p className="mt-1 text-xs text-muted-foreground">
                        {t('systemPage.example')} <code className="break-all font-mono">{form.topic}spBv1.0/DDATA/…</code>
                    </p>
                </SettingsField>
                <SettingsField label={t('systemPage.cloud_write_title')}
                    help={<>{t('systemPage.cloud_write_hint')} <code className="break-all font-mono">{form.topic.split('/').filter(Boolean)[0] || '…'}/sys/write/&#123;org_id&#125;/…</code></>}>
                    <OrgChecks value={form.orgs} onChange={(orgs) => set({ orgs })} />
                    {form.orgs.length === 0 && <p className="mt-2 text-sm text-muted-foreground">{t('systemPage.cloud_write_none')}</p>}
                </SettingsField>
                <div className="pt-4">
                    <MqttProbeButton target="cloud" host={form.host} port={Number(form.port)} username={form.username} password={form.password} />
                </div>
            </div>
        </SettingsCard>
    );
}

/** The release of the page and of the server: after an update an old page still open shows the two differ. */
export function VersionLine() {
    const { t } = useTranslation();
    const { data } = useQuery({ queryKey: ['system-version'], queryFn: healthApi.version, staleTime: 5 * 60_000 });
    return (
        <dl className="flex flex-wrap gap-x-6 gap-y-1 text-sm" data-testid="system-version">
            <div className="flex gap-1.5"><dt className="text-muted-foreground">{t('system.version_ui')}</dt><dd>{formatVersion(UI_VERSION, UI_COMMIT)}</dd></div>
            <div className="flex gap-1.5"><dt className="text-muted-foreground">{t('system.version_server')}</dt><dd>{data ? formatVersion(data.version, data.commit) : '…'}</dd></div>
        </dl>
    );
}

export default function MqttSettings({ settings, onSaved }: CardProps) {
    const isGlobalAdmin = useAuthStore((s) => s.isGlobalAdmin());
    return (
        <div className="space-y-6">
            <BrokerCard settings={settings} onSaved={onSaved} />
            <PublishCard settings={settings} onSaved={onSaved} />
            <CommandsCard settings={settings} onSaved={onSaved} />
            <CloudCard settings={settings} onSaved={onSaved} />
            <MqttConnectGuide brokerMode={settings.mqtt_broker_mode === 'external' ? 'external' : 'internal'}
                externalHost={settings.mqtt_external_host ?? ''} externalPort={intOr(settings.mqtt_external_port, 1883)} />
            {isGlobalAdmin && <MqttMaintenancePanel />}
        </div>
    );
}
