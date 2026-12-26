import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Download, Printer } from '@/components/icons';

import { complianceApi } from '@/api/compliance';
import AccessReviews from '@/components/compliance/AccessReviews';
import AccountPolicyTab from '@/components/compliance/AccountPolicyTab';
import SignaturesList from '@/components/compliance/SignaturesList';
import SignedActions from '@/components/compliance/SignedActions';
import { Button } from '@/components/ui/button';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { useAuthStore } from '@/stores/useAuthStore';

/** Electronic signatures: the list, the actions that need one, the account policy, the access reviews. */
const SignaturesPage = () => {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const [tab, setTab] = useState('signatures');
    const download = async () => {
        try {
            saveBlob(await complianceApi.exportSignatures(), 'signatures.csv');
        } catch (e) {
            showApiError(e, t('compliance.audit.export_failed'));
        }
    };
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('compliance.signatures.title')}
                description={t('compliance.signatures.subtitle')}
                actions={<>
                    <Button variant="outline" onClick={download}><Download size={16} /> {t('compliance.audit.export_csv')}</Button>
                    {tab === 'signatures' && <MoreActions actions={[{ id: 'print', label: t('compliance.print.button'), icon: Printer, onSelect: () => window.setTimeout(() => window.print(), 100) }]} />}
                </>}
            />
            <Tabs value={tab} onValueChange={setTab}>
                <TabsList>
                    <TabsTrigger value="signatures">{t('compliance.signatures.tab')}</TabsTrigger>
                    <TabsTrigger value="actions">{t('compliance.actions.tab')}</TabsTrigger>
                    {isAdmin() && <TabsTrigger value="policy">{t('compliance.policy.tab')}</TabsTrigger>}
                    {isAdmin() && <TabsTrigger value="reviews">{t('compliance.reviews.tab')}</TabsTrigger>}
                </TabsList>
                <TabsContent value="signatures"><SignaturesList /></TabsContent>
                <TabsContent value="actions"><SignedActions /></TabsContent>
                {isAdmin() && <TabsContent value="policy"><AccountPolicyTab /></TabsContent>}
                {isAdmin() && <TabsContent value="reviews"><AccessReviews /></TabsContent>}
            </Tabs>
        </div>
    );
};

export default SignaturesPage;
