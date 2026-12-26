import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { AlertTriangle } from '@/components/icons';
import type { IncidentStatus, Stage } from '@/api/incidents';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Textarea } from '@/components/ui/textarea';

/** The note that goes with a change of status; dismissing an incident needs one. */
export function StatusDialog({ to, owed, onClose, onConfirm }: { to: IncidentStatus | null; owed: Stage[]; onClose: () => void; onConfirm: (note: string) => void }) {
    const { t } = useTranslation();
    const [note, setNote] = useState('');
    const needs = to === 'dismissed';
    return (
        <Dialog open={!!to} onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-md">
                <DialogHeader>
                    <DialogTitle>{to ? t('nis2.status_to', { status: t(`nis2.status.${to}`) }) : ''}</DialogTitle>
                    <DialogDescription>{t(needs ? 'nis2.dismiss_help' : 'nis2.status_note_help')}</DialogDescription>
                </DialogHeader>
                {to === 'closed' && owed.length > 0 && (
                    <Alert variant="warning"><AlertTriangle aria-hidden />
                        <AlertDescription>{t('nis2.close_owed', { list: [...new Set(owed)].map((s) => t(`nis2.stage.${s}`)).join(', ') })}</AlertDescription>
                    </Alert>
                )}
                <Field label={t('nis2.note')} htmlFor="st-note" optional={!needs}>
                    <Textarea id="st-note" rows={3} value={note} onChange={(e) => setNote(e.target.value)} />
                </Field>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={needs && !note.trim()} onClick={() => onConfirm(note)}>{t('nis2.status_confirm')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
