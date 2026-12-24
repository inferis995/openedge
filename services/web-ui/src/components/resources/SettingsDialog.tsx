// The module's settings: the times and the price of the resources that have
// none of their own.
import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { resourcesApi, type ResourceSettings } from '@/api/resources';
import { TimezoneField } from '@/components/settings/TimezoneField';
import { isValidTimeZone } from '@/components/settings/timezones';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { showApiSuccess } from '@/lib/api-error-handler';
import { DEFAULT_TIMEZONE, settingsForm, settingsInput, type SettingsForm } from '@/lib/resources';
import { FormField, FormFooter, Refusal, TagField } from './common';
import { useReread } from './useResources';

export function SettingsDialog({ settings, onClose }: { settings: ResourceSettings; onClose: () => void }) {
    const { t } = useTranslation();
    const reread = useReread();
    const [f, setF] = useState(() => settingsForm(settings));
    const set = (change: Partial<SettingsForm>) => setF({ ...f, ...change });
    const input = settingsInput(f);
    const save = useMutation({
        mutationFn: (s: ResourceSettings) => resourcesApi.saveSettings(s),
        onSuccess: () => { reread(); showApiSuccess(t('res.saved')); onClose(); },
    });
    const number = (k: 'lead_min' | 'lag_min' | 'default_min' | 'merge_gap_min' | 'price_kwh', label: string, hint: string) => (
        <FormField id={`st-${k}`} label={label} hint={hint}>
            <Input id={`st-${k}`} type="number" min={0} step="any" value={f[k]} onChange={(e) => set({ [k]: e.target.value })} />
        </FormField>
    );
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t('res.set.title')}</DialogTitle>
                    <DialogDescription>{t('res.set.help')}</DialogDescription>
                </DialogHeader>
                <form id="resource-settings" className="grid gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); if (input) save.mutate(input); }}>
                    {number('lead_min', t('res.set.lead'), t('res.set.lead_hint'))}
                    {number('lag_min', t('res.set.lag'), t('res.set.lag_hint'))}
                    {number('default_min', t('res.set.default'), t('res.set.default_hint'))}
                    {number('merge_gap_min', t('res.set.gap'), t('res.set.gap_hint'))}
                    {number('price_kwh', t('res.set.price'), t('res.set.price_hint'))}
                    <FormField id="st-currency" label={t('res.set.currency')}>
                        <Input id="st-currency" value={f.currency} maxLength={8} onChange={(e) => set({ currency: e.target.value.toUpperCase() })} />
                    </FormField>
                    <FormField id="st-timezone" label={t('res.set.timezone')}>
                        <TimezoneField id="st-timezone" value={f.timezone} onChange={(v) => set({ timezone: v })} fallback={DEFAULT_TIMEZONE} />
                    </FormField>
                    <TagField label={t('res.set.energy_tag')} value={f.energy_tag_id} onChange={(id) => set({ energy_tag_id: id })} hint={t('res.set.energy_hint')} />
                    <div className="sm:col-span-2"><Refusal error={save.error} /></div>
                </form>
                <FormFooter form="resource-settings" problem={input && isValidTimeZone(input.timezone) ? null : t('res.set.problem')} pending={save.isPending} onClose={onClose} />
            </DialogContent>
        </Dialog>
    );
}
