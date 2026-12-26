import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { AlertTriangle, Info } from '@/components/icons';
import { incidentsApi, type Incident, type Stage } from '@/api/incidents';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { defaultChannel, fromLocalInput, toLocalInput } from '@/lib/incidents';

/** The record of a submission a person made on the authority's own channel. */
export function SubmitDialog({ org, x, stage, lang, channels, open, onOpenChange, incomplete, onDone }: {
    org: number; x: Incident; stage: Stage; lang: 'it' | 'en'; channels: string[]; open: boolean; onOpenChange: (v: boolean) => void; incomplete: boolean; onDone: () => void;
}) {
    const { t } = useTranslation();
    const [at, setAt] = useState(toLocalInput(new Date().toISOString()));
    const [protocol, setProtocol] = useState('');
    const [channel, setChannel] = useState(defaultChannel(stage));
    const [note, setNote] = useState('');
    const submit = useMutation({
        mutationFn: () => incidentsApi.submit(org, x.id, { stage, language: lang, submitted_at: fromLocalInput(at), protocol, channel, note }),
        onSuccess: (r) => { toast.success(t('nis2.recorded', { hash: r.sha256.slice(0, 12) })); onOpenChange(false); onDone(); },
        onError: (e) => showApiError(e, t('nis2.submit_failed')),
    });
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('nis2.record_title', { stage: t(`nis2.stage.${stage}`) })}</DialogTitle>
                    <DialogDescription>{t('nis2.record_help')}</DialogDescription>
                </DialogHeader>
                {x.drill && <Alert variant="info"><Info aria-hidden /><AlertDescription>{t('nis2.drill_submit')}</AlertDescription></Alert>}
                {incomplete && <Alert variant="warning"><AlertTriangle aria-hidden /><AlertDescription>{t('nis2.incomplete_submit')}</AlertDescription></Alert>}
                <form id="nis2-submit" className="grid gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); submit.mutate(); }}>
                    <Field label={t('nis2.submitted_at')} htmlFor="nis2-sub-at">
                        <Input id="nis2-sub-at" type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} required />
                    </Field>
                    <Field label={t('nis2.channel')} htmlFor="nis2-sub-ch">
                        <NativeSelect id="nis2-sub-ch" className="w-full" value={channel} onChange={(e) => setChannel(e.target.value)}>
                            {[...new Set([defaultChannel(stage), ...channels])].map((c) => <option key={c} value={c}>{t(`nis2.channels.${c}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('nis2.protocol')} htmlFor="nis2-sub-proto" className="sm:col-span-2">
                        <Input id="nis2-sub-proto" value={protocol} onChange={(e) => setProtocol(e.target.value)} placeholder={t('nis2.protocol_placeholder')} />
                    </Field>
                    <Field label={t('nis2.note')} htmlFor="nis2-sub-note" className="sm:col-span-2">
                        <Textarea id="nis2-sub-note" rows={2} value={note} onChange={(e) => setNote(e.target.value)} />
                    </Field>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button type="submit" form="nis2-submit" disabled={submit.isPending}>{t('nis2.record')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
