import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, FileText, Info } from '@/components/icons';

import { complianceApi } from '@/api/compliance';
import SignaturesList from '@/components/compliance/SignaturesList';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { Section } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';

const CHAPTERS = ['system', 'config', 'iq', 'oq', 'matrix', 'approval'] as const;

/** The IQ/OQ documentation pack: a template for the customer's validation team. */
const ValidationPackPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const download = async (format: 'md' | 'pdf') => {
        try {
            saveBlob(await complianceApi.validationPack(format), `openedge-iq-oq-pack.${format}`);
        } catch (e) {
            showApiError(e, t('compliance.validation.failed'));
        }
    };
    const approve = useMutation({
        mutationFn: () => complianceApi.approve('validation_pack', 'current'),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['esign-signatures'] }); showApiSuccess(t('compliance.validation.approved')); },
        onError: (e) => showApiError(e, t('compliance.validation.approve_failed')),
    });
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('compliance.validation.title')}
                description={t('compliance.validation.subtitle')}
                secondaryActions={<Button variant="outline" onClick={() => approve.mutate()} disabled={approve.isPending}>{t('compliance.validation.approve')}</Button>}
                actions={<>
                    <Button onClick={() => download('pdf')}><Download size={16} /> {t('compliance.validation.download_pdf')}</Button>
                    <MoreActions actions={[{ id: 'md', label: t('compliance.validation.download_md'), icon: FileText, onSelect: () => void download('md') }]} />
                </>}
            />

            <Section title={t('compliance.validation.contents_title')}>
                <ol className="divide-y rounded-lg border bg-card text-sm">
                    {CHAPTERS.map((k, i) => (
                        <li key={k} className="grid grid-cols-[1.5rem_minmax(0,1fr)] gap-x-2 px-4 py-2.5 md:grid-cols-[1.5rem_minmax(0,1fr)_minmax(0,2fr)]">
                            <span className="text-muted-foreground">{i + 1}</span>
                            <span className="font-medium">{t(`compliance.validation.contents.${k}`)}</span>
                            <span className="text-muted-foreground max-md:col-start-2">{t(`compliance.validation.contents_help.${k}`)}</span>
                        </li>
                    ))}
                </ol>
            </Section>

            <Alert>
                <Info />
                <div className="max-w-[90ch]">
                    <p className="font-semibold">{t('compliance.validation.disclaimer_title')}</p>
                    <p>{t('compliance.validation.disclaimer')}</p>
                </div>
            </Alert>

            <Section title={t('compliance.validation.approvals')}>
                <SignaturesList recordType="validation_pack" empty={{ title: t('compliance.validation.not_approved'), description: t('compliance.validation.not_approved_hint') }} />
            </Section>
        </div>
    );
};

export default ValidationPackPage;
