// Creates or changes a resource: what it is called, the point commanded for
// its bookings, the fixed hours it is compared with, the services it offers
// with the tags that meter them.
import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus, X } from '@/components/icons';

import { resourcesApi, type Resource } from '@/api/resources';
import { useOrgTags } from '@/components/automation/useOrgTags';
import { useOrgSites } from '@/components/buildings/useOrgSites';
import { NativeSelect } from '@/components/ui/native-select';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { showApiSuccess } from '@/lib/api-error-handler';
import { resourceForm, resourceInput, resourceProblem, WEEK, type ResourceForm } from '@/lib/resources';
import { FormField, FormFooter, NumberInput, Refusal, TagField } from './common';
import { useReread, useResources, useResourceSettings, useServices } from './useResources';

export function ResourceDialog({ resource, onClose }: { resource?: Resource; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const reread = useReread();
    const { data: sites = [] } = useOrgSites();
    const { data: tags = [] } = useOrgTags();
    const { data: services = [] } = useServices();
    const { data: settings } = useResourceSettings();
    const { data: others = [] } = useResources();
    const [f, setF] = useState(() => resourceForm(resource));
    const set = (change: Partial<ResourceForm>) => setF({ ...f, ...change });
    const text = (k: 'code' | 'name' | 'kind' | 'on_value' | 'off_value' | 'lead_min' | 'lag_min' | 'power_kw' | 'fixed_start' | 'fixed_end') =>
        ({ id: `rs-${k}`, value: f[k], onChange: (e: { target: { value: string } }) => set({ [k]: e.target.value }) });
    const setService = (i: number, change: Partial<ResourceForm['services'][number]>) =>
        set({ services: f.services.map((s, j) => (j === i ? { ...s, ...change } : s)) });
    const save = useMutation({
        mutationFn: () => resourcesApi.save(resourceInput(f), resource?.id),
        onSuccess: () => { reread(); showApiSuccess(t('res.saved')); onClose(); },
    });
    // Only a BACnet point has a schedule to go back to.
    const bacnet = tags.find((tag) => tag.id === f.command_tag_id)?.driver_type === 'BACNET_IP';
    const setCommand = (id: number | null) =>
        set({ command_tag_id: id, ...(tags.find((tag) => tag.id === id)?.driver_type === 'BACNET_IP' ? {} : { off_mode: 'write' as const }) });
    const problem = resourceProblem(f);
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{resource ? t('res.edit', { code: resource.code }) : t('res.new')}</DialogTitle>
                    <DialogDescription>{t('res.form.help')}</DialogDescription>
                </DialogHeader>
                <form id="resource" className="grid gap-6" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
                    <div className="grid gap-3 sm:grid-cols-2">
                        <FormField id="rs-code" label={t('res.form.code')} hint={resource && t('res.form.code_hint_edit')}><Input {...text('code')} maxLength={64} autoComplete="off" /></FormField>
                        <FormField id="rs-name" label={t('res.form.name')}><Input {...text('name')} maxLength={120} /></FormField>
                        <FormField id="rs-kind" label={t('res.form.kind')}>
                            <Input {...text('kind')} maxLength={64} list="rs-kinds" placeholder={t('res.form.kind_ph')} />
                            <datalist id="rs-kinds">{[...new Set(others.map((o) => o.kind).filter(Boolean))].map((k) => <option key={k} value={k} />)}</datalist>
                        </FormField>
                        <FormField id="rs-site" label={t('res.form.site')}>
                            <NativeSelect id="rs-site" value={f.site_id ?? ''} onChange={(e) => set({ site_id: Number(e.target.value) || null })}>
                                <option value="">{t('res.form.no_site')}</option>
                                {sites.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                            </NativeSelect>
                        </FormField>
                    </div>

                    <fieldset className="grid gap-3 sm:grid-cols-2">
                        <legend className="mb-1 text-sm font-semibold">{t('res.form.command')}</legend>
                        <p className="text-sm text-muted-foreground sm:col-span-2">{t('res.form.command_help')}</p>
                        <TagField className="sm:col-span-2" label={t('res.form.command_tag')} value={f.command_tag_id} onChange={setCommand} />
                        {f.command_tag_id !== null && (
                            <>
                                <FormField id="rs-on_value" label={t('res.form.on_value')}><NumberInput {...text('on_value')} signed placeholder="1" /></FormField>
                                <FormField id="rs-off_value" label={t('res.form.off_value')} hint={f.off_mode === 'release' && t('res.form.off_value_release')}>
                                    <NumberInput {...text('off_value')} signed placeholder="0" />
                                </FormField>
                                {(bacnet || f.off_mode === 'release') && (
                                    <FormField id="rs-off-mode" label={t('res.form.off_mode')} className="sm:col-span-2">
                                        <NativeSelect id="rs-off-mode" value={f.off_mode} onChange={(e) => set({ off_mode: e.target.value as ResourceForm['off_mode'] })}>
                                            <option value="write">{t('res.form.off_write')}</option>
                                            <option value="release">{t('res.form.off_release')}</option>
                                        </NativeSelect>
                                    </FormField>
                                )}
                                <FormField id="rs-lead_min" label={t('res.form.lead')}><NumberInput {...text('lead_min')} placeholder={settings && String(settings.lead_min)} /></FormField>
                                <FormField id="rs-lag_min" label={t('res.form.lag')}><NumberInput {...text('lag_min')} placeholder={settings && String(settings.lag_min)} /></FormField>
                                <p className="-mt-2 text-xs text-muted-foreground sm:col-span-2">{t('res.form.times_hint')}</p>
                            </>
                        )}
                        <div className="flex items-start gap-2 sm:col-span-2">
                            <Switch id="rs-enabled" checked={f.enabled} onCheckedChange={(v) => set({ enabled: v })} />
                            <label htmlFor="rs-enabled" className="text-sm">
                                <span className="font-medium">{t('res.form.enabled')}</span><br />
                                <span className="text-xs text-muted-foreground">{t('res.form.enabled_hint')}</span>
                            </label>
                        </div>
                    </fieldset>

                    <fieldset className="grid grid-cols-2 gap-3 sm:grid-cols-3">
                        <legend className="mb-1 text-sm font-semibold">{t('res.form.compare')}</legend>
                        <p className="col-span-full text-sm text-muted-foreground">{t('res.form.compare_help')}</p>
                        <FormField id="rs-fixed_start" label={t('res.form.fixed_start')}><Input {...text('fixed_start')} type="time" /></FormField>
                        <FormField id="rs-fixed_end" label={t('res.form.fixed_end')}><Input {...text('fixed_end')} type="time" /></FormField>
                        <FormField id="rs-power_kw" label={t('res.form.power')} className="max-sm:col-span-2"><NumberInput {...text('power_kw')} placeholder="0" /></FormField>
                        <div role="group" aria-label={t('res.form.days')} className="col-span-full grid gap-1">
                            <span className="text-sm font-medium leading-5">{t('res.form.days')}</span>
                            <div className="grid grid-cols-7 gap-1 sm:flex">
                                {WEEK.map((d) => (
                                    <Button key={d} type="button" size="sm" className="px-0 sm:min-w-12" variant={f.fixed_days.includes(d) ? 'default' : 'outline'} aria-pressed={f.fixed_days.includes(d)}
                                        onClick={() => set({ fixed_days: WEEK.filter((x) => (x === d) !== f.fixed_days.includes(x)) })}>
                                        {new Date(2023, 0, 1 + d).toLocaleDateString(i18n.language, { weekday: 'short' })}
                                    </Button>
                                ))}
                            </div>
                        </div>
                        <TagField className="col-span-full" label={t('res.form.avail_tag')} value={f.avail_tag_id} onChange={(id) => set({ avail_tag_id: id })} hint={t('res.form.avail_hint')} />
                    </fieldset>

                    <fieldset className="grid gap-3">
                        <legend className="mb-1 text-sm font-semibold">{t('res.form.services')}</legend>
                        <p className="text-sm text-muted-foreground">{t('res.form.services_help')}</p>
                        {f.services.map((s, i) => (
                            <div key={i} role="group" aria-label={`${t('res.form.service')} ${i + 1}`} className="grid gap-3 rounded-md border p-3 sm:grid-cols-2">
                                <div className="flex items-end gap-1 sm:col-span-2">
                                    <FormField id={`rs-service-${i}`} label={t('res.form.service')} className="min-w-0 flex-1">
                                        <NativeSelect id={`rs-service-${i}`} value={s.service_id || ''} onChange={(e) => setService(i, { service_id: Number(e.target.value) })}>
                                            <option value="">{t('res.form.pick_service')}</option>
                                            {services.filter((o) => o.id === s.service_id || !f.services.some((x) => x.service_id === o.id))
                                                .map((o) => <option key={o.id} value={o.id}>{o.name ? `${o.code} (${o.name})` : o.code}</option>)}
                                        </NativeSelect>
                                    </FormField>
                                    <Button type="button" variant="ghost" size="icon" aria-label={t('res.form.remove_service')}
                                        onClick={() => set({ services: f.services.filter((_, j) => j !== i) })}><X className="size-4" aria-hidden /></Button>
                                </div>
                                <TagField label={t('res.form.run_tag')} value={s.run_tag_id} onChange={(id) => setService(i, { run_tag_id: id })} />
                                <TagField label={t('res.form.power_tag')} value={s.power_tag_id} onChange={(id) => setService(i, { power_tag_id: id })} />
                            </div>
                        ))}
                        {services.length === 0
                            ? <p className="text-sm text-muted-foreground">{t('res.form.no_services')}</p>
                            : f.services.length < services.length && (
                                <Button type="button" variant="outline" size="sm" className="w-fit"
                                    onClick={() => set({ services: [...f.services, { service_id: 0, run_tag_id: null, power_tag_id: null }] })}>
                                    <Plus className="size-4" aria-hidden /> {t('res.form.add_service')}
                                </Button>
                            )}
                    </fieldset>
                    <Refusal error={save.error} />
                </form>
                <FormFooter form="resource" problem={problem && t(`res.form.problem.${problem}`)} pending={save.isPending} onClose={onClose} />
            </DialogContent>
        </Dialog>
    );
}
