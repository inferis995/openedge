import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { protocolServersApi, type ProtocolServerSettings } from '@/api/protocolServers';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';

const splitHosts = (text: string) => text.split(',').map((h) => h.trim()).filter(Boolean);

export function SettingsTab({ readOnly }: { readOnly: boolean }) {
    const q = useQuery({ queryKey: ['protocol-servers', 'settings'], queryFn: protocolServersApi.settings });
    return (
        <QueryState isLoading={q.isLoading} error={q.data ? undefined : q.error} onRetry={() => void q.refetch()}>
            {/* No host name saved yet comes as null. */}
            {q.data && <SettingsForm stored={{ ...q.data, opcua_hostnames: q.data.opcua_hostnames ?? [] }} readOnly={readOnly} />}
        </QueryState>
    );
}

function SettingsForm({ stored, readOnly }: { stored: ProtocolServerSettings; readOnly: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [draft, setDraft] = useState<ProtocolServerSettings | null>(null);
    // As typed: rebuilt from the list at every key, it would eat the comma.
    const [hosts, setHosts] = useState<string | null>(null);
    const [saving, setSaving] = useState(false);
    const s = draft ?? stored;
    const set = (patch: Partial<ProtocolServerSettings>) => setDraft({ ...s, ...patch });
    const reset = () => { setDraft(null); setHosts(null); };
    const save = async () => {
        if ((s.bacnet_writes && !stored.bacnet_writes) || (s.opcua_writes && !stored.opcua_writes)) {
            const ok = await confirmAction({ title: t('protocolServers.settings.writes_confirm_title'),
                description: t('protocolServers.settings.writes_confirm'), confirmLabel: t('protocolServers.settings.enable_writes') });
            if (!ok) return;
        }
        setSaving(true);
        try {
            await protocolServersApi.saveSettings(s);
            await qc.invalidateQueries({ queryKey: ['protocol-servers'] });
            reset();
            showApiSuccess(t('protocolServers.saved'));
        } catch (e) {
            showApiError(e);
        } finally {
            setSaving(false);
        }
    };
    const toggle = (id: string, key: 'enabled' | 'writes' | 'allow_none' | 'allow_anonymous', checked: boolean, onChange: (v: boolean) => void, disabled = false, help?: ReactNode) => (
        <SettingsField id={id} label={t(`protocolServers.settings.${key}`)} help={help}>
            <Switch id={id} checked={checked} onCheckedChange={onChange} disabled={readOnly || disabled} />
        </SettingsField>
    );
    const number = (id: string, label: string, key: 'bacnet_port' | 'bacnet_device_instance' | 'opcua_port') => (
        <SettingsField id={id} label={label}>
            <Input id={id} type="number" className="w-36" value={s[key]} disabled={readOnly} onChange={(e) => set({ [key]: Number(e.target.value) })} />
        </SettingsField>
    );
    return (
        <div className="space-y-6">
            <SettingsCard title="BACnet/IP" description={t('protocolServers.settings.bacnet_hint')}>
                <div className="divide-y">
                    {toggle('bacnet-on', 'enabled', s.bacnet_enabled, (v) => set({ bacnet_enabled: v, bacnet_writes: v && s.bacnet_writes }), false, t('protocolServers.settings.bacnet_security'))}
                    {toggle('bacnet-writes', 'writes', s.bacnet_writes, (v) => set({ bacnet_writes: v }), !s.bacnet_enabled, t('protocolServers.settings.writes_hint'))}
                    {number('bacnet-port', t('protocolServers.settings.udp_port'), 'bacnet_port')}
                    {number('bacnet-dev', t('protocolServers.settings.device_instance'), 'bacnet_device_instance')}
                    <SettingsField id="bacnet-name" label={t('protocolServers.settings.device_name')}>
                        <Input id="bacnet-name" value={s.bacnet_device_name} disabled={readOnly} onChange={(e) => set({ bacnet_device_name: e.target.value })} />
                    </SettingsField>
                    <SettingsField id="bacnet-loc" label={t('protocolServers.settings.location')}>
                        <Input id="bacnet-loc" value={s.bacnet_location} disabled={readOnly} onChange={(e) => set({ bacnet_location: e.target.value })} />
                    </SettingsField>
                </div>
            </SettingsCard>
            <SettingsCard title="OPC UA" description={t('protocolServers.settings.opcua_hint')}>
                <div className="divide-y">
                    {toggle('opcua-on', 'enabled', s.opcua_enabled, (v) => set({ opcua_enabled: v, opcua_writes: v && s.opcua_writes }), false, t('protocolServers.settings.opcua_security'))}
                    {toggle('opcua-writes', 'writes', s.opcua_writes, (v) => set({ opcua_writes: v }), !s.opcua_enabled, t('protocolServers.settings.writes_hint_opcua'))}
                    {number('opcua-port', t('protocolServers.settings.tcp_port'), 'opcua_port')}
                    <SettingsField id="opcua-hosts" label={t('protocolServers.settings.hostnames')} help={t('protocolServers.settings.hostnames_hint')}>
                        <Input id="opcua-hosts" value={hosts ?? s.opcua_hostnames.join(', ')} disabled={readOnly} placeholder="bms.example.local"
                            onChange={(e) => { setHosts(e.target.value); set({ opcua_hostnames: splitHosts(e.target.value) }); }} />
                    </SettingsField>
                    {toggle('opcua-anon', 'allow_anonymous', s.opcua_allow_anonymous, (v) => set({ opcua_allow_anonymous: v }), false, t('protocolServers.settings.allow_anonymous_hint'))}
                    {toggle('opcua-none', 'allow_none', s.opcua_allow_none, (v) => set({ opcua_allow_none: v }), false, t('protocolServers.settings.allow_none_hint'))}
                </div>
            </SettingsCard>
            {!readOnly && (
                <div className="space-y-2 rounded-lg border bg-card px-5 py-3">
                    <SaveBar dirty={JSON.stringify(s) !== JSON.stringify(stored)} saving={saving} onSave={() => void save()} onReset={reset} className="w-full" />
                    {stored.updated_by && <p className="text-xs text-muted-foreground">{t('protocolServers.settings.updated', { by: stored.updated_by })}</p>}
                </div>
            )}
        </div>
    );
}
