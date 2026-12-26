import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { haccpApi, type CCP, type HACCPVerification } from '@/api/compliance';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';

const KINDS = ['record_review', 'calibration', 'observation', 'other'];
const RESULTS: HACCPVerification['result'][] = ['ok', 'not_ok'];

/** The check that a control point does its job: the probe calibrated, the records read again. */
export default function VerificationDialog({ ccps, point, onClose }: { ccps: CCP[]; point?: number; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [ccp, setCcp] = useState(String(point ?? ccps[0]?.id ?? ''));
    const [kind, setKind] = useState(KINDS[0]);
    const [result, setResult] = useState<string>('ok');
    const [note, setNote] = useState('');
    // What was wrong has to be written down: a failed check with no reason helps nobody.
    const missing = result === 'not_ok' && !note.trim();
    const save = useMutation({
        mutationFn: () => haccpApi.addVerification({ ccp_id: Number(ccp), kind, result, note: note.trim() }),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['haccp-verifications'] }); showApiSuccess(t('haccp.ver.saved')); onClose(); },
        onError: (e) => showApiError(e, t('haccp.ver.failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('haccp.ver.title')}</DialogTitle>
                    <DialogDescription>{t('haccp.ver.help')}</DialogDescription>
                </DialogHeader>
                <form id="verification" className="grid gap-4" onSubmit={(e) => { e.preventDefault(); if (ccp && !missing) save.mutate(); }}>
                    <Field label={t('haccp.ccp')} htmlFor="ver-ccp">
                        <NativeSelect id="ver-ccp" className="w-full" value={ccp} onChange={(e) => setCcp(e.target.value)}>
                            {ccps.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
                        </NativeSelect>
                    </Field>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('haccp.kind_label')} htmlFor="ver-kind">
                            <NativeSelect id="ver-kind" className="w-full" value={kind} onChange={(e) => setKind(e.target.value)}>
                                {KINDS.map((k) => <option key={k} value={k}>{t(`haccp.ver_kind.${k}`)}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('haccp.result')} htmlFor="ver-result">
                            <NativeSelect id="ver-result" className="w-full" value={result} onChange={(e) => setResult(e.target.value)}>
                                {RESULTS.map((r) => <option key={r} value={r}>{t(`haccp.ver_result.${r}`)}</option>)}
                            </NativeSelect>
                        </Field>
                    </div>
                    <Field label={t('haccp.note')} htmlFor="ver-note" optional={result === 'ok'}>
                        <Textarea id="ver-note" rows={3} maxLength={2000} value={note} onChange={(e) => setNote(e.target.value)} />
                    </Field>
                </form>
                <DialogFooter className="sm:items-center">
                    {missing && <p className="text-xs text-muted-foreground max-sm:order-last sm:mr-auto">{t('haccp.ver.why')}</p>}
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="verification" disabled={!ccp || missing || save.isPending}>{t('haccp.ver.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
