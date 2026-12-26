import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { CertificatesTab } from '@/components/protocol-servers/CertificatesTab';
import { PointsTab } from '@/components/protocol-servers/PointsTab';
import { SettingsTab } from '@/components/protocol-servers/SettingsTab';
import { StatusTab } from '@/components/protocol-servers/StatusTab';
import { UsersTab } from '@/components/protocol-servers/UsersTab';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { useAuthStore } from '@/stores/useAuthStore';

/**
 * Impostazioni › Integrazioni › Server BACnet e OPC UA: OpenEdge as a device
 * other supervisors read (docs/modules/PROTOCOL_SERVERS.md). Off by default;
 * writes off by default even with a server on.
 */
export default function ProtocolServersPage() {
    const { t } = useTranslation();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const [tab, setTab] = useState('status');
    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('protocolServers.title')} description={t('protocolServers.description')} />
            <Tabs value={tab} onValueChange={setTab}>
                <TabsList>
                    <TabsTrigger value="status">{t('protocolServers.tab.status')}</TabsTrigger>
                    <TabsTrigger value="settings">{t('protocolServers.tab.settings')}</TabsTrigger>
                    <TabsTrigger value="points">{t('protocolServers.tab.points')}</TabsTrigger>
                    {isAdmin && <TabsTrigger value="users">{t('protocolServers.tab.users')}</TabsTrigger>}
                    {isAdmin && <TabsTrigger value="certificates">{t('protocolServers.tab.certificates')}</TabsTrigger>}
                </TabsList>
                <TabsContent value="status" className="pt-4"><StatusTab onOpenSettings={isAdmin ? () => setTab('settings') : undefined} /></TabsContent>
                <TabsContent value="settings" className="pt-4"><SettingsTab readOnly={!isAdmin} /></TabsContent>
                <TabsContent value="points" className="pt-4"><PointsTab readOnly={!isAdmin} /></TabsContent>
                {isAdmin && <TabsContent value="users" className="pt-4"><UsersTab /></TabsContent>}
                {isAdmin && <TabsContent value="certificates" className="pt-4"><CertificatesTab /></TabsContent>}
            </Tabs>
        </div>
    );
}
