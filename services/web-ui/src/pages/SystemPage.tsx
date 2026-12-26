import { useTranslation } from 'react-i18next';

import BackupPanel from '@/components/system/BackupPanel';
import DatabaseSettings from '@/components/system/DatabaseSettings';
import { InfluxDBSettings } from '@/components/system/InfluxSettings';
import KPITargets from '@/components/system/KPITargets';
import MqttSettings, { VersionLine } from '@/components/system/MqttSettings';
import NotificationDelivery from '@/components/system/NotificationDelivery';
import NotificationsSettings from '@/components/system/NotificationsSettings';
import { useSystemSettings } from '@/components/system/useSystemSettings';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { useNavigationStore } from '@/stores/useNavigationStore';

/**
 * The platform's settings, one section at a time: the settings area
 * (/settings/system/…) says which one and draws the title. Each section is in
 * components/system.
 */
const SystemPage = ({ section }: { section: string }) => {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const { settings, loading, error, reload } = useSystemSettings(selectedOrgId);

    const body = () => {
        // Its figures do not wait for the settings, and its form says when it has none.
        if (section === 'database') return <DatabaseSettings settings={settings} orgId={selectedOrgId} onSaved={reload} />;
        // The state of the backups is worth seeing also when the settings do not load.
        if (section === 'backup' && !loading) return <BackupPanel settings={settings} onSaved={() => void reload()} />;
        if (loading) return <PageSkeleton variant="form" rows={5} />;
        if (!settings) return <ErrorState title={t('systemPage.settings_load_failed')} error={error} onRetry={() => void reload()} />;
        switch (section) {
            case 'notifications':
                return (
                    <>
                        <NotificationsSettings initial={settings} onSaved={reload} />
                        <NotificationDelivery />
                    </>
                );
            case 'kpi': return <KPITargets initial={settings} onSaved={reload} />;
            case 'integrations': return <InfluxDBSettings initial={settings} onSaved={reload} />;
            default: return <MqttSettings settings={settings} onSaved={reload} />;
        }
    };

    return (
        <div className="max-w-4xl space-y-6">
            {section === 'mqtt' && <VersionLine />}
            {body()}
        </div>
    );
};

export { InfluxDBSettings };
export default SystemPage;
