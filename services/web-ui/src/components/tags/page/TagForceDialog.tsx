import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { tagsApi } from '@/api/tags';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import type { LiveValue } from '@/hooks/useRealtime';
import { formatApiError, showApiError } from '@/lib/api-error-handler';
import { QUALITY_GOOD } from '@/lib/quality';
import type { Tag } from '@/types';
import { forcedNow, problemText, type Problem } from '../tagFields';
import { ForcedNote } from './ForcedNote';
import { parseValue, proposedValue } from './tagValue';
import { ValueInput } from './ValueInput';

const MINUTES = [15, 60, 240, 480, 1440, 10080, 0] as const;

/** Puts a value in place of the device's for a time, saying why, and takes it away. */
export function TagForceDialog({ tag, live, onClose, onChanged }: { tag: Tag; live?: LiveValue; onClose: () => void; onChanged: () => void }) {
    const { t } = useTranslation();
    const forced = forcedNow(tag) !== null;
    const [text, setText] = useState(() => (typeof live?.value === 'boolean' && live.quality === QUALITY_GOOD && !forced ? String(live.value) : proposedValue(tag, live)));
    const [minutes, setMinutes] = useState(60);
    const [reason, setReason] = useState('');
    const [problem, setProblem] = useState<Problem>();
    const [noReason, setNoReason] = useState(false);
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);

    const force = async () => {
        const parsed = parseValue(tag, text);
        setProblem('problem' in parsed ? parsed.problem : undefined);
        setNoReason(!reason.trim());
        if (!('value' in parsed) || !reason.trim()) return;
        setBusy(true);
        try {
            await tagsApi.force(tag.id, parsed.value, reason.trim(), minutes);
            toast.success(t('tagForce.done'));
            onChanged();
            onClose();
        } catch (err) {
            setError(formatApiError(err).message);
        } finally {
            setBusy(false);
        }
    };
    const remove = async () => {
        setBusy(true);
        try {
            await tagsApi.unforce(tag.id);
            toast.success(t('tagForce.removed'));
            onChanged();
            onClose();
        } catch (err) {
            showApiError(err, t('tagForce.remove_failed'));
        } finally {
            setBusy(false);
        }
    };

    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="outline-none sm:max-w-md" onOpenAutoFocus={(e) => { e.preventDefault(); (e.currentTarget as HTMLElement).focus(); }}>
                <DialogHeader>
                    <DialogTitle>{t('tagForce.title', { name: tag.alias })}</DialogTitle>
                    <DialogDescription>{t('tagForce.subtitle')}</DialogDescription>
                </DialogHeader>
                <ForcedNote tag={tag} />
                <form className="contents" onSubmit={(e) => { e.preventDefault(); void force(); }}>
                    <Field label={t('tagForce.value')} htmlFor="tag-force-value" error={problemText(t, problem)}>
                        <ValueInput id="tag-force-value" label={t('tagForce.value')} tag={tag} value={text} onValueChange={(v) => { setText(v); setProblem(undefined); }} invalid={!!problem} />
                    </Field>
                    <Field label={t('tagForce.for')} htmlFor="tag-force-minutes">
                        <NativeSelect id="tag-force-minutes" className="w-full" value={minutes} onChange={(e) => setMinutes(Number(e.target.value))}>
                            {MINUTES.map((m) => <option key={m} value={m}>{t(`tagForce.minutes.${m}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('tagForce.reason')} htmlFor="tag-force-reason" error={noReason ? t('tagForce.reason_required') : undefined}>
                        <Input id="tag-force-reason" value={reason} maxLength={500} placeholder={t('tagForce.reason_placeholder')} aria-invalid={noReason}
                            onChange={(e) => { setReason(e.target.value); setNoReason(false); }} />
                    </Field>
                    <FormError>{error && `${t('tagForce.failed')}: ${error}`}</FormError>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        {forced && <Button type="button" variant="outline" disabled={busy} onClick={() => void remove()}>{t('tagForce.remove')}</Button>}
                        <Button type="submit" disabled={busy}>{t('tagForce.submit')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
