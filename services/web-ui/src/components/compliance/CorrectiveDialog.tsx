import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { DISPOSITIONS, haccpApi, type Deviation } from '@/api/compliance';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { fmtWhen } from '@/lib/mesFormat';
import { fmtLimits, fmtReading } from './haccpText';

/** What was done about a deviation and what became of the product. */
export default function CorrectiveDialog({ deviation, onClose }: { deviation: Deviation | null; onClose: () => void }) {
    // A new form for each deviation: what was typed for one never ends up on another.
    return deviation && <CorrectiveForm key={deviation.id} deviation={deviation} onClose={onClose} />;
}

function CorrectiveForm({ deviation: d, onClose }: { deviation: Deviation; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { data: ccps } = useQuery({ queryKey: ['haccp-ccps'], queryFn: haccpApi.ccps });
    const ccp = ccps?.find((c) => c.id === d.ccp_id);
    const [what, setWhat] = useState('');
    const [disp, setDisp] = useState<string>('held');
    const [note, setNote] = useState('');
    const save = useMutation({
        mutationFn: () => haccpApi.correctiveAction(d.id, { action_taken: what, product_disposition: disp, disposition_note: note }),
        onSuccess: () => {
            ['haccp-status', 'haccp-deviations', 'esign-signatures'].forEach((k) => qc.invalidateQueries({ queryKey: [k] }));
            showApiSuccess(t('haccp.corrective.saved'));
            onClose();
        },
        onError: (e) => showApiError(e, t('haccp.corrective.failed')),
    });
    const unit = <span className="font-normal text-muted-foreground">{ccp?.unit}</span>;
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('haccp.corrective.title', { name: d.ccp_name })}</DialogTitle>
                    <DialogDescription>{t('haccp.corrective.help')}</DialogDescription>
                </DialogHeader>
                <DetailList>
                    <DetailItem label={t('haccp.started')}>{fmtWhen(d.started_at)}</DetailItem>
                    <DetailItem label={t('haccp.peak')}><span className="text-status-critical">{fmtReading(d.peak_value, i18n.language, d)}</span> {unit}</DetailItem>
                    <DetailItem label={t('haccp.limit')}>{fmtLimits(d, i18n.language, t)} {unit}</DetailItem>
                    {ccp?.corrective_plan && <DetailItem label={t('haccp.planned')}>{ccp.corrective_plan}</DetailItem>}
                </DetailList>
                <form id="corrective" className="grid gap-4" onSubmit={(e) => { e.preventDefault(); if (what.trim()) save.mutate(); }}>
                    <Field label={t('haccp.corrective.what')} htmlFor="ca-what"><Textarea id="ca-what" rows={3} value={what} onChange={(e) => setWhat(e.target.value)} /></Field>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('haccp.corrective.disposition')} htmlFor="ca-disp">
                            <NativeSelect id="ca-disp" className="w-full" value={disp} onChange={(e) => setDisp(e.target.value)}>
                                {DISPOSITIONS.map((x) => <option key={x} value={x}>{t(`haccp.disposition.${x}`)}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('haccp.corrective.note')} htmlFor="ca-note" optional><Input id="ca-note" value={note} onChange={(e) => setNote(e.target.value)} /></Field>
                    </div>
                </form>
                <DialogFooter className="sm:items-center">
                    {!what.trim() && <p className="text-xs text-muted-foreground max-sm:order-last sm:mr-auto">{t('haccp.corrective.missing')}</p>}
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="corrective" disabled={!what.trim() || save.isPending}>{t('haccp.corrective.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
