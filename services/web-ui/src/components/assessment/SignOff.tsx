import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle } from '@/components/icons';
import { assessmentApi, type Assessment } from '@/api/assessment';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';

/** The sign-off that freezes an assessment: what it holds, what stops changing, the note. */
export function SignOff({ org, a, onClose }: { org: number; a: Assessment; onClose: (done: boolean) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [note, setNote] = useState('');
    const freeze = useMutation({
        mutationFn: () => assessmentApi.freeze(org, a.id, note),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['asm'] });
            void qc.invalidateQueries({ queryKey: ['asm-list'] });
            showApiSuccess(t('asm.frozen_done'));
            onClose(true);
        },
        onError: (e) => showApiError(e, t('asm.freeze_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose(false)}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('asm.signoff')}</DialogTitle>
                    <DialogDescription>{t('asm.signoff_help')}</DialogDescription>
                </DialogHeader>
                {a.summary.unanswered > 0 && <Alert variant="warning"><AlertTriangle aria-hidden /><AlertDescription>{t('asm.signoff_unanswered', { count: a.summary.unanswered })}</AlertDescription></Alert>}
                <ul className="list-disc space-y-1 pl-5 text-sm">
                    <li>{t('asm.signoff_point1', { answered: a.summary.applicable - a.summary.unanswered, total: a.summary.applicable })}</li>
                    <li>{t('asm.signoff_point3')}</li>
                    <li>{t('asm.signoff_point2')}</li>
                </ul>
                <Field label={t('asm.signoff_note')} htmlFor="so-note" optional>
                    <Textarea id="so-note" rows={3} value={note} onChange={(e) => setNote(e.target.value)} />
                </Field>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onClose(false)}>{t('common.cancel')}</Button>
                    <Button onClick={() => freeze.mutate()} disabled={freeze.isPending}>{t('asm.signoff_confirm')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
