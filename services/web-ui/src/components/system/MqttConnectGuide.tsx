import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { SettingsCard } from '@/components/settings/SettingsCard';

interface Props {
    brokerMode: 'internal' | 'external';
    externalHost: string;
    externalPort: number;
}

const Code = ({ children }: { children: ReactNode }) => <code className="block break-all font-mono text-sm">{children}</code>;

const Row = ({ label, children }: { label: string; children: ReactNode }) => (
    <div className="grid gap-1 py-3 first:pt-0 last:pb-0 sm:grid-cols-[11rem_minmax(0,1fr)] sm:gap-4">
        <dt className="text-sm font-medium">{label}</dt>
        <dd className="min-w-0 space-y-1 text-sm">{children}</dd>
    </div>
);

const Note = ({ children }: { children: ReactNode }) => <p className="text-muted-foreground">{children}</p>;

/**
 * How another system (a SCADA, Node-RED, a MES) reads OpenEdge's data.
 *
 * The broker settings said which broker the drivers publish to, and nothing
 * about what they publish there. Someone connecting an external client had to
 * find the topic layout in the source.
 */
export default function MqttConnectGuide({ brokerMode, externalHost, externalPort }: Props) {
    const { t } = useTranslation();
    const host = brokerMode === 'external' && externalHost ? externalHost : window.location.hostname;
    const port = brokerMode === 'external' ? externalPort : 1883;
    const seg = ['org', 'site', 'area', 'line', 'machine', 'tag'].map((s) => `{${t(`mqttSettings.seg_${s}`)}}`).join('/');
    const link = 'font-medium text-primary hover:underline';

    return (
        <SettingsCard title={t('mqttSettings.guide_title')} description={t('mqttSettings.guide_desc')}
            footer={<Link to="/settings/system/mqtt-monitor" className={`mr-auto text-sm ${link}`}>{t('mqttSettings.guide_monitor')}</Link>}>
            <dl className="divide-y">
                <Row label={t('mqttSettings.guide_broker')}>
                    <Code>{host}:{port}</Code>
                    <Note>{brokerMode === 'internal' ? t('mqttSettings.guide_broker_internal') : t('mqttSettings.guide_broker_external')}</Note>
                </Row>
                <Row label={t('mqttSettings.guide_access')}>
                    <p>{t('mqttSettings.guide_access_desc')} <Link to="/settings/security/mqtt" className={link}>{t('settings.item.mqtt_logins')}</Link></p>
                </Row>
                <Row label={t('mqttSettings.guide_values')}>
                    <Code>uns/{seg}</Code>
                    <Code><span className="text-muted-foreground">uns/1/stabilimento-milano/reparto-forni/linea-1/forno-2/temperatura-zona-1</span></Code>
                    <Note>{t('mqttSettings.guide_values_uns')}</Note>
                </Row>
                <Row label={t('mqttSettings.guide_payload')}>
                    <Code>{'{"tag_id": 42, "org_id": 1, "v": 71.3, "ts": 1790000000000, "q": 0}'}</Code>
                    <Note>{t('mqttSettings.guide_payload_desc')}</Note>
                </Row>
                <Row label={t('mqttSettings.guide_beside')}>
                    <Code>…/_meta</Code>
                    <Note>{t('mqttSettings.guide_meta_desc')}</Note>
                    <Code>…/_set</Code>
                    <Note>{t('mqttSettings.guide_set_desc')}</Note>
                    <Code>…/_events/alarm</Code>
                    <Note>{t('mqttSettings.guide_events_desc')}</Note>
                </Row>
                <Row label={t('mqttSettings.guide_sparkplug')}>
                    <Code>spBv1.0/&#123;group&#125;/DDATA/&#123;edge node&#125;/&#123;device&#125;</Code>
                    <Note>{t('mqttSettings.guide_sparkplug_desc')}</Note>
                </Row>
                <Row label={t('mqttSettings.guide_health')}>
                    <Code>sys/health/&#123;org id&#125;/&#123;gateway id&#125;</Code>
                    <Note>{t('mqttSettings.guide_health_desc')}</Note>
                </Row>
            </dl>
        </SettingsCard>
    );
}
