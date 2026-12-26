import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { assessmentApi, type FrameworkSummary, type Question } from '@/api/assessment';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { splitName } from './format';

/** A question of the organization's own, added to one of the catalogs. */
export function CustomQuestionDialog({ org, frameworks, onClose }: { org: number; frameworks: FrameworkSummary[]; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const [cq, setCq] = useState({ framework: 'quickcheck', id: 'C-', text: '', guidance: '', remediation: '', weight: 3 });
    const [tried, setTried] = useState(false);
    const save = useMutation({
        mutationFn: () => {
            const said = (s: string) => (lang.startsWith('it') ? { it: s, en: '' } : { it: '', en: s });
            const question: Partial<Question> = { id: cq.id.trim(), weight: cq.weight, text: said(cq.text), guidance: said(cq.guidance), remediation: said(cq.remediation) };
            return assessmentApi.saveCustom(org, { framework: cq.framework, active: true, question });
        },
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['asm', 'custom', org] }); void qc.invalidateQueries({ queryKey: ['asm-frameworks'] }); onClose(); },
        onError: (e) => showApiError(e, t('asm.set.custom_failed')),
    });
    const noText = !cq.text.trim();
    const noId = cq.id.trim().length < 3;
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader><DialogTitle>{t('asm.set.custom_new')}</DialogTitle><DialogDescription>{t('asm.set.custom_new_help')}</DialogDescription></DialogHeader>
                <form className="grid grid-cols-[minmax(0,1fr)] gap-4 sm:grid-cols-[minmax(0,1fr)_9rem_6rem]"
                    onSubmit={(e) => { e.preventDefault(); setTried(true); if (!noText && !noId) save.mutate(); }}>
                    <Field label={t('asm.set.catalog')} htmlFor="cq-fw">
                        <NativeSelect id="cq-fw" value={cq.framework} onChange={(e) => setCq({ ...cq, framework: e.target.value })}>
                            {frameworks.map((f) => <option key={f.key} value={f.key}>{splitName(f.name, lang).short}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('asm.set.code')} htmlFor="cq-id" error={tried && noId && t('asm.set.need_code')}>
                        <Input id="cq-id" value={cq.id} onChange={(e) => setCq({ ...cq, id: e.target.value })} />
                    </Field>
                    <Field label={t('asm.set.weight')} htmlFor="cq-w">
                        <NativeSelect id="cq-w" value={cq.weight} onChange={(e) => setCq({ ...cq, weight: Number(e.target.value) })}>
                            {[1, 2, 3, 4, 5].map((w) => <option key={w} value={w}>{w}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('asm.question')} htmlFor="cq-t" className="sm:col-span-3" error={tried && noText && t('asm.set.need_text')}>
                        <Textarea id="cq-t" rows={2} value={cq.text} onChange={(e) => setCq({ ...cq, text: e.target.value })} />
                    </Field>
                    <Field label={t('asm.iv.guidance')} htmlFor="cq-g" className="sm:col-span-3" optional>
                        <Textarea id="cq-g" rows={2} value={cq.guidance} onChange={(e) => setCq({ ...cq, guidance: e.target.value })} />
                    </Field>
                    <Field label={t('asm.iv.remediation')} htmlFor="cq-r" className="sm:col-span-3" optional>
                        <Textarea id="cq-r" rows={2} value={cq.remediation} onChange={(e) => setCq({ ...cq, remediation: e.target.value })} />
                    </Field>
                    <DialogFooter className="sm:col-span-3">
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={save.isPending}>{t('asm.set.custom_add')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
