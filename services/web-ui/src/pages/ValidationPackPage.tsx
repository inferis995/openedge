import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, ClipboardCheck, FileDown, PenLine } from 'lucide-react';

import { complianceApi } from '@/api/compliance';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { Button } from '@/components/ui/button';
import SignaturesList from '@/components/compliance/SignaturesList';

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
            <div>
                <h2 className="flex items-center gap-2 text-2xl font-semibold tracking-tight"><ClipboardCheck size={22} /> {t('compliance.validation.title')}</h2>
                <p className="text-muted-foreground">{t('compliance.validation.subtitle')}</p>
            </div>
            <div className="flex gap-3 rounded-lg border border-amber-500/50 bg-amber-500/5 p-4 text-sm">
                <AlertTriangle className="shrink-0 text-amber-600" size={18} />
                <div>
                    <div className="font-semibold">{t('compliance.validation.disclaimer_title')}</div>
                    <p>{t('compliance.validation.disclaimer')}</p>
                </div>
            </div>
            <ul className="list-disc space-y-1 pl-6 text-sm">
                {(['system', 'config', 'iq', 'oq', 'matrix', 'approval'] as const).map((k) => <li key={k}>{t(`compliance.validation.contents.${k}`)}</li>)}
            </ul>
            <div className="flex flex-wrap gap-2">
                <Button className="gap-2" onClick={() => download('pdf')}><FileDown size={16} /> PDF</Button>
                <Button variant="outline" className="gap-2" onClick={() => download('md')}><FileDown size={16} /> Markdown</Button>
                <Button variant="outline" className="gap-2" onClick={() => approve.mutate()}><PenLine size={16} /> {t('compliance.validation.approve')}</Button>
            </div>
            <SignaturesList recordType="validation_pack" compact />
        </div>
    );
};

export default ValidationPackPage;
