import { useTranslation } from 'react-i18next';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { StatusBadge } from '@/components/ui/status-badge';
import { BASE, quality } from './format';

// desc = i18n key, resolved with t() at render.
const ENDPOINTS = [
    { method: 'GET', path: '/equipment', desc: 'i3xPage.ep_equipment_list' },
    { method: 'GET', path: '/equipment/:id', desc: 'i3xPage.ep_equipment_get' },
    { method: 'GET', path: '/equipment/:id/children', desc: 'i3xPage.ep_equipment_children' },
    { method: 'GET', path: '/equipment/:id/properties', desc: 'i3xPage.ep_equipment_properties' },
    { method: 'GET', path: '/equipment/:id/properties/:propId', desc: 'i3xPage.ep_equipment_property' },
    { method: 'GET', path: '/properties', desc: 'i3xPage.ep_properties_list' },
    { method: 'GET', path: '/properties/:id', desc: 'i3xPage.ep_property_get' },
    { method: 'GET', path: '/properties/:id/history', desc: 'i3xPage.ep_property_history' },
    { method: 'PUT', path: '/properties/:id/value', desc: 'i3xPage.ep_property_write' },
    { method: 'POST', path: '/properties/values', desc: 'i3xPage.ep_properties_batch' },
    { method: 'GET', path: '/alarms', desc: 'i3xPage.ep_alarms_list' },
    { method: 'GET', path: '/alarms/history', desc: 'i3xPage.ep_alarms_history' },
    { method: 'POST', path: '/alarms/:id/acknowledge', desc: 'i3xPage.ep_alarm_ack' },
];

const IDS = [
    { what: 'i3xPage.id_org', id: 'org-1', type: 'Assembly' },
    { what: 'i3xPage.id_site', id: 'site-5', type: 'Assembly' },
    { what: 'i3xPage.id_area', id: 'area-2', type: 'Assembly' },
    { what: 'i3xPage.id_gateway', id: 'gw-3', type: 'Equipment' },
    { what: 'i3xPage.id_tag', id: 'tag-42', type: 'Property' },
    { what: 'i3xPage.id_alarm', id: 'alarm-7', type: 'Alarm' },
];

const RIGHTS = ['read', 'write', 'admin'] as const;

/** What a client needs to use the API: endpoints, ids, quality, rights. */
export function Reference() {
    const { t } = useTranslation();
    return (
        <>
            <SettingsCard title={t('i3xPage.endpoints_title')} description={<>{t('i3xPage.endpoints_desc')} <span className="font-mono">{BASE}</span></>}>
                <ul className="divide-y">
                    {ENDPOINTS.map((e) => (
                        <li key={e.method + e.path} className="grid gap-x-6 gap-y-0.5 py-2 first:pt-0 last:pb-0 md:grid-cols-2">
                            <p className="flex min-w-0 gap-3 font-mono text-sm"><span className="w-9 shrink-0 text-muted-foreground">{e.method}</span><span className="break-all">{e.path}</span></p>
                            <p className="min-w-0 break-words text-sm text-muted-foreground max-md:pl-12">{t(e.desc)}</p>
                        </li>
                    ))}
                </ul>
            </SettingsCard>
            <SettingsCard title={t('i3xPage.id_mapping')} description={t('i3xPage.id_mapping_desc')}>
                <DetailList columns={2}>
                    {IDS.map((r) => <DetailItem key={r.id} label={t(r.what)}><span className="font-mono">{r.id}</span> <span className="font-normal text-muted-foreground">{r.type}</span></DetailItem>)}
                </DetailList>
            </SettingsCard>
            <SettingsCard title={t('i3xPage.quality_codes')} description={t('i3xPage.quality_codes_desc')}>
                <ul className="divide-y text-sm">
                    {[192, 64, 0].map((q) => {
                        const s = quality(q);
                        return (
                            <li key={q} className="flex flex-wrap items-center gap-x-6 gap-y-1 py-2 first:pt-0 last:pb-0">
                                <span className="w-9 font-mono">{q}</span>
                                <span className="w-24"><StatusBadge tone={s.tone}>{t(s.key)}</StatusBadge></span>
                                <span className="text-muted-foreground">{t(`i3xPage.quality_${q}`)}</span>
                            </li>
                        );
                    })}
                </ul>
            </SettingsCard>
            <SettingsCard title={t('i3xPage.permissions')}>
                <ul className="divide-y text-sm">
                    {RIGHTS.map((r) => (
                        <li key={r} className="grid gap-x-6 gap-y-0.5 py-2 first:pt-0 last:pb-0 md:grid-cols-2">
                            <span className="font-medium">{t(`i3xPage.perm_${r}_who`)}</span>
                            <span className="text-muted-foreground">{t(`i3xPage.perm_${r}`)}</span>
                        </li>
                    ))}
                </ul>
            </SettingsCard>
        </>
    );
}
