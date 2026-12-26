// Creates or changes a connector: where the bookings of another system come
// from and which of its columns fills which field.
import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { resourcesApi, type Connector } from '@/api/resources';
import { NativeSelect } from '@/components/ui/native-select';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { Switch } from '@/components/ui/switch';
import { showApiSuccess } from '@/lib/api-error-handler';
import { connectorForm, connectorInput, EVENT_FIELDS, MAIN_FIELDS, SPAN_FIELDS, type ConnectorForm } from '@/lib/resources';
import { FormField, FormFooter, Refusal } from './common';
import { useReread } from './useResources';

type Text = Exclude<{ [K in keyof ConnectorForm]: ConnectorForm[K] extends string ? K : never }[keyof ConnectorForm], 'kind' | 'delimiter'>;

export function ConnectorDialog({ connector, onClose }: { connector?: Connector; onClose: () => void }) {
    const { t } = useTranslation();
    const reread = useReread();
    const { data: fields = MAIN_FIELDS } = useQuery({ queryKey: ['resources', 'fields'], queryFn: resourcesApi.fields, staleTime: Infinity });
    const [f, setF] = useState(() => connectorForm(connector));
    const [all, setAll] = useState(false);
    const set = (change: Partial<ConnectorForm>) => setF({ ...f, ...change });
    const save = useMutation({
        mutationFn: () => resourcesApi.saveConnector(connectorInput(f), connector?.id),
        onSuccess: () => { reread(); showApiSuccess(t('res.saved')); onClose(); },
    });
    const text = (k: Text, label: string, hint?: string, className?: string, placeholder?: string) => (
        <FormField id={`cn-${k}`} label={label} hint={hint} className={className}>
            <Input id={`cn-${k}`} placeholder={placeholder} value={f[k]} onChange={(e) => set({ [k]: e.target.value })} />
        </FormField>
    );
    // One already mapped is always shown, also while its column is typed anew.
    const mapped = (k: string) => f.mapping[k] !== undefined;
    const main = f.events ? [...MAIN_FIELDS.filter((k) => !SPAN_FIELDS.includes(k)), ...EVENT_FIELDS] : MAIN_FIELDS;
    const usable = fields.filter((k) => (f.events ? !SPAN_FIELDS.includes(k) || mapped(k) : !EVENT_FIELDS.includes(k)));
    const shown = usable.filter((k) => all || main.includes(k) || mapped(k));
    const legend = 'mb-1 text-sm font-semibold';
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{connector ? t('res.conn.edit', { name: connector.name }) : t('res.conn.new')}</DialogTitle>
                    <DialogDescription>{t('res.conn.help')}</DialogDescription>
                </DialogHeader>
                <form id="connector" className="grid gap-6" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
                    <div className="grid gap-3 sm:grid-cols-2">
                        {text('name', t('res.conn.name'))}
                        <FormField id="cn-kind" label={t('res.conn.kind')}>
                            <NativeSelect id="cn-kind" value={f.kind} onChange={(e) => set({ kind: e.target.value as ConnectorForm['kind'] })}>
                                {(['csv', 'rest'] as const).map((k) => <option key={k} value={k}>{t(`res.conn.kinds.${k}`)}</option>)}
                            </NativeSelect>
                        </FormField>
                        {f.kind === 'csv' ? (
                            <FormField id="cn-delimiter" label={t('res.conn.delimiter')}>
                                <NativeSelect id="cn-delimiter" value={f.delimiter} onChange={(e) => set({ delimiter: e.target.value })}>
                                    <option value=";">{t('res.conn.delim.semicolon')}</option>
                                    <option value=",">{t('res.conn.delim.comma')}</option>
                                    <option value="tab">{t('res.conn.delim.tab')}</option>
                                    <option value="|">{t('res.conn.delim.pipe')}</option>
                                </NativeSelect>
                            </FormField>
                        ) : (
                            <>
                                {text('url', t('res.conn.url'), t('res.conn.url_hint'), 'sm:col-span-2')}
                                <FormField id="cn-interval" label={t('res.conn.interval')} hint={t('res.conn.interval_hint')}>
                                    <Input id="cn-interval" type="number" min={1} max={1440} value={f.interval_min} onChange={(e) => set({ interval_min: e.target.value })} />
                                </FormField>
                                {text('items_path', t('res.conn.items_path'), t('res.conn.items_hint'))}
                                <FormField id="cn-secret" label={t('res.conn.secret')} className="sm:col-span-2">
                                    <div className="flex flex-wrap items-center gap-2">
                                        <Input id="cn-secret" type="password" autoComplete="new-password" className="min-w-0 flex-1 basis-56" value={f.secret ?? ''}
                                            placeholder={connector?.has_secret && f.secret === null ? t('res.conn.secret_kept') : undefined}
                                            onChange={(e) => set({ secret: e.target.value || null })} />
                                        {connector?.has_secret && (f.secret === ''
                                            ? <Button type="button" variant="outline" onClick={() => set({ secret: null })}>{t('res.conn.secret_undo')}</Button>
                                            : <Button type="button" variant="outline" onClick={() => set({ secret: '' })}>{t('res.conn.secret_remove')}</Button>)}
                                    </div>
                                    {f.secret === '' && <p role="status" className="text-xs text-status-warning">{t('res.conn.secret_removed')}</p>}
                                </FormField>
                                {text('auth_header', t('res.conn.auth_header'), undefined, undefined, 'Authorization')}
                                {text('auth_prefix', t('res.conn.auth_prefix'), undefined, undefined, /^(authorization)?$/i.test(f.auth_header.trim()) ? 'Bearer' : undefined)}
                            </>
                        )}
                        <label className="flex items-start gap-3 sm:col-span-2">
                            <Switch checked={f.enabled} onCheckedChange={(enabled) => set({ enabled })} className="mt-0.5" />
                            <span className="text-sm"><span className="font-medium">{t('res.conn.enabled')}</span><span className="block text-xs text-muted-foreground">{t('res.conn.enabled_hint')}</span></span>
                        </label>
                    </div>

                    <fieldset className="grid gap-3">
                        <legend className={legend}>{t('res.conn.mapping')}</legend>
                        <RadioGroup value={f.events ? 'event' : 'booking'} onValueChange={(v) => set({ events: v === 'event' })} aria-label={t('res.conn.rows')}>
                            <p className="text-sm text-muted-foreground">{t('res.conn.rows')}</p>
                            <label className="flex min-h-8 items-center gap-2 text-sm"><RadioGroupItem value="booking" />{t('res.conn.rows_booking')}</label>
                            <label className="flex min-h-8 items-center gap-2 text-sm"><RadioGroupItem value="event" />{t('res.conn.rows_event')}</label>
                        </RadioGroup>
                        <p className="text-sm text-muted-foreground">{t('res.conn.mapping_help')}</p>
                        <div className="grid gap-3 sm:grid-cols-2">
                            {shown.map((k) => (
                                <FormField key={k} id={`map-${k}`} label={t(`res.conn.field.${k}`)} hint={k === 'external_id' && t('res.conn.id_hint')}>
                                    <Input id={`map-${k}`} value={f.mapping[k] ?? ''} placeholder={k} onChange={(e) => set({ mapping: { ...f.mapping, [k]: e.target.value } })} />
                                </FormField>
                            ))}
                        </div>
                        <Button type="button" variant="ghost" size="sm" className="w-fit" onClick={() => setAll(!all)}>{t(all ? 'res.conn.less' : 'res.conn.more')}</Button>
                    </fieldset>

                    <fieldset className="grid gap-3 sm:grid-cols-2">
                        <legend className={legend}>{t('res.conn.format')}</legend>
                        <p className="text-sm text-muted-foreground sm:col-span-2">{t('res.conn.format_help')}</p>
                        {text('time_layout', t('res.conn.time_layout'), t('res.conn.layout_hint'))}
                        {text('date_layout', t('res.conn.date_layout'))}
                        {f.events && text('start_values', t('res.conn.start_values'))}
                        {f.events && text('end_values', t('res.conn.end_values'))}
                        {text('cancel_values', t('res.conn.cancel_values'))}
                    </fieldset>
                    <Refusal error={save.error} />
                </form>
                <FormFooter form="connector" problem={f.name.trim() ? null : t('res.conn.problem')} pending={save.isPending} onClose={onClose} />
            </DialogContent>
        </Dialog>
    );
}
