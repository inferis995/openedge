import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { complianceApi } from '@/api/compliance';
import IntegrityProofs from '@/components/compliance/IntegrityProofs';
import LegalHolds from '@/components/compliance/LegalHolds';
import RetentionArchives from '@/components/compliance/RetentionArchives';
import RetentionPolicies from '@/components/compliance/RetentionPolicies';
import TagGroups from '@/components/compliance/TagGroups';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';

/** Retention policies, legal holds, tag groups, archives and the history's integrity proofs. */
const RetentionPage = () => {
    const { t } = useTranslation();
    const { data: groups = [], isLoading, error, refetch } = useQuery({ queryKey: ['ret-groups'], queryFn: complianceApi.tagGroups });
    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('compliance.retention.title')} description={t('compliance.retention.subtitle')} />
            <Tabs defaultValue="policies">
                <TabsList>
                    <TabsTrigger value="policies">{t('compliance.retention.tab')}</TabsTrigger>
                    <TabsTrigger value="holds">{t('compliance.holds.tab')}</TabsTrigger>
                    <TabsTrigger value="groups">{t('compliance.groups.tab')}</TabsTrigger>
                    <TabsTrigger value="archives">{t('compliance.archives.tab')}</TabsTrigger>
                    <TabsTrigger value="proofs">{t('compliance.proofs.tab')}</TabsTrigger>
                </TabsList>
                <TabsContent value="policies"><RetentionPolicies groups={groups} /></TabsContent>
                <TabsContent value="holds"><LegalHolds /></TabsContent>
                <TabsContent value="groups"><TagGroups groups={groups} isLoading={isLoading} error={error} onRetry={() => void refetch()} /></TabsContent>
                <TabsContent value="archives"><RetentionArchives /></TabsContent>
                <TabsContent value="proofs"><IntegrityProofs groups={groups} /></TabsContent>
            </Tabs>
        </div>
    );
};

export default RetentionPage;
