// Holds a resource on or off by hand, until a time or until somebody puts it
// back to automatic. The command goes at once.
import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { resourcesApi, type Mode, type Resource } from '@/api/resources';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { showApiSuccess } from '@/lib/api-error-handler';
import { fromLocalInput, toLocalInput } from '@/lib/incidents';
import { isForced } from '@/lib/resources';
import { FormField, FormFooter, Refusal } from './common';
import { useReread } from './useResources';

const HOUR = 3600_000;

export function OverrideDialog({ resource, onClose }: { resource: Resource; onClose: () => void }) {
    const { t } = useTranslation();
    const reread = useReread();
    const [now] = useState(() => Date.now());
    const forced = isForced(resource, now);
    // By default the other state than now: what a hand is there for.
    const [mode, setMode] = useState<Mode>(forced ? resource.mode : resource.state === 'on' ? 'off' : 'on');
    const [ends, setEnds] = useState(!forced || !!resource.mode_until);
    const [until, setUntil] = useState(toLocalInput((forced && resource.mode_until) || new Date(now + HOUR).toISOString()));
    const save = useMutation({
        mutationFn: () => resourcesApi.setMode(resource.id, mode, mode !== 'auto' && ends ? fromLocalInput(until) : undefined),
        onSuccess: () => { reread(); showApiSuccess(t(`res.mode.done.${mode}`, { code: resource.code })); onClose(); },
    });
    const past = mode !== 'auto' && ends && !(Date.parse(until) > now);
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('res.mode.title', { code: resource.code })}</DialogTitle>
                    <DialogDescription>{t('res.mode.help')}</DialogDescription>
                </DialogHeader>
                <form id="override" className="grid gap-4" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
                    <RadioGroup value={mode} onValueChange={(v) => setMode(v as Mode)} aria-label={t('res.mode.what')}>
                        {(['on', 'off', 'auto'] as const).map((m) => (
                            <label key={m} className="flex min-h-8 items-center gap-2 text-sm"><RadioGroupItem value={m} />{t(`res.mode.${m}`)}</label>
                        ))}
                    </RadioGroup>
                    {mode !== 'auto' && (
                        <fieldset className="grid gap-2">
                            <legend className="mb-1 text-sm font-semibold">{t('res.mode.end')}</legend>
                            <RadioGroup value={ends ? 'until' : 'forever'} onValueChange={(v) => setEnds(v === 'until')} aria-label={t('res.mode.end')}>
                                <label className="flex min-h-8 items-center gap-2 text-sm"><RadioGroupItem value="until" />{t('res.mode.until')}</label>
                                <label className="flex min-h-8 items-center gap-2 text-sm"><RadioGroupItem value="forever" />{t('res.mode.forever')}</label>
                            </RadioGroup>
                            {ends && (
                                <FormField id="ov-until" label={t('res.mode.until_at')}>
                                    <Input id="ov-until" type="datetime-local" value={until} onChange={(e) => setUntil(e.target.value)} />
                                </FormField>
                            )}
                        </fieldset>
                    )}
                    <Refusal error={save.error} />
                </form>
                <FormFooter form="override" label={t('res.mode.apply')} problem={past ? t('res.mode.past') : null} pending={save.isPending} onClose={onClose} />
            </DialogContent>
        </Dialog>
    );
}
