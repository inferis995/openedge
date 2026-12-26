import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { SlidersHorizontal } from '@/components/icons';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RowActions } from '@/components/table/RowActions';
import { sitesApi } from '@/api/sites';
import { energyApi, type Tariff } from '@/api/energy';
import { CARRIERS, FieldGroup, numOrNull, Qty, useCarrierUnits } from '@/components/energy/common';
import { dayText } from '@/components/energy/period';
import { localDay } from '@/lib/automation';
import { confirmAction } from '@/lib/confirm';
import { apiError, fmt } from '@/lib/energyFormat';
import { ListHead, useCalendars, useLang, type CalendarOption } from './shared';
import type { Site } from '@/types';

const newTariff = (): Tariff => ({
    name: '', site_id: null, carrier: 'electricity', calendar: 'it-arera-f123', valid_from: '', valid_to: '', prices: {}, fixed_per_unit: 0, currency: 'EUR',
});

function TariffDialog({ initial, calendars, sites, saving, onSave, onClose }: {
    initial: Tariff; calendars: CalendarOption[]; sites: Site[]; saving: boolean; onSave: (x: Tariff) => void; onClose: () => void;
}) {
    const { t } = useTranslation();
    const units = useCarrierUnits();
    const [edit, setEdit] = useState(initial);
    const [tried, setTried] = useState(false);
    const bands = calendars.find((c) => c.value === edit.calendar)?.bands ?? Object.keys(edit.prices);
    const errors = {
        name: !edit.name.trim() && t('energy.settings.need_name'),
        prices: Object.keys(edit.prices).length === 0 && t('energy.settings.need_price'),
        until: !!edit.valid_from && !!edit.valid_to && edit.valid_to < edit.valid_from && t('energy.settings.need_order'),
    };
    const per = `€/${units[edit.carrier] ?? t('energy.settings.unit')}`;
    const save = () => {
        setTried(true);
        if (!Object.values(errors).some(Boolean)) onSave(edit);
    };
    return (
        <Dialog open onOpenChange={(v) => !v && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{t(edit.id ? 'energy.settings.edit_tariff' : 'energy.settings.new_tariff')}</DialogTitle></DialogHeader>
                <FieldGroup>
                    <Field label={t('energy.meters.name')} htmlFor="tf-name" error={tried && errors.name} className="sm:col-span-2">
                        <Input id="tf-name" value={edit.name} onChange={(e) => setEdit({ ...edit, name: e.target.value })} />
                    </Field>
                    <Field label={t('energy.carrier')} htmlFor="tf-carrier">
                        <NativeSelect id="tf-carrier" className="w-full" value={edit.carrier} onChange={(e) => setEdit({ ...edit, carrier: e.target.value as Tariff['carrier'] })}>
                            {CARRIERS.map((c) => <option key={c} value={c}>{t(`energy.carriers.${c}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('energy.site')} htmlFor="tf-site">
                        <NativeSelect id="tf-site" className="w-full" value={edit.site_id ?? ''} onChange={(e) => setEdit({ ...edit, site_id: numOrNull(e.target.value) })}>
                            <option value="">{t('energy.settings.all_sites')}</option>
                            {sites.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('energy.settings.valid_from')} htmlFor="tf-from" optional>
                        <Input id="tf-from" type="date" value={edit.valid_from} onChange={(e) => setEdit({ ...edit, valid_from: e.target.value })} />
                    </Field>
                    <Field label={t('energy.settings.valid_until')} htmlFor="tf-to" optional error={tried && errors.until}>
                        <Input id="tf-to" type="date" value={edit.valid_to} onChange={(e) => setEdit({ ...edit, valid_to: e.target.value })} />
                    </Field>
                </FieldGroup>
                <FieldGroup title={`${t('energy.settings.prices')} (${per})`}>
                    <Field label={t('energy.settings.calendar')} htmlFor="tf-cal" className="sm:col-span-2">
                        <NativeSelect id="tf-cal" className="w-full" value={edit.calendar} onChange={(e) => setEdit({ ...edit, calendar: e.target.value })}>
                            {calendars.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
                        </NativeSelect>
                    </Field>
                    <div className="space-y-1.5 sm:col-span-2">
                        <div className="grid grid-cols-3 gap-3">
                            {bands.map((b) => (
                                <Field key={b} label={b} htmlFor={`tf-b-${b}`}>
                                    <Input id={`tf-b-${b}`} type="number" step="any" value={edit.prices[b] ?? ''} onChange={(e) => {
                                        const prices = { ...edit.prices };
                                        const v = numOrNull(e.target.value);
                                        if (v === null) delete prices[b]; else prices[b] = v;
                                        setEdit({ ...edit, prices });
                                    }} />
                                </Field>
                            ))}
                        </div>
                        {tried && errors.prices && <p role="alert" className="text-xs font-medium text-status-critical">{errors.prices}</p>}
                    </div>
                    <Field label={t('energy.settings.fixed')} htmlFor="tf-fixed" hint={t('energy.settings.fixed_hint')} className="sm:col-span-2">
                        <Input id="tf-fixed" type="number" step="any" className="sm:w-40" value={edit.fixed_per_unit} onChange={(e) => setEdit({ ...edit, fixed_per_unit: Number(e.target.value) })} />
                    </Field>
                </FieldGroup>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={saving} onClick={save}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** What each unit of energy costs, band by band, and from when. */
export function TariffsTab({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const lang = useLang();
    const qc = useQueryClient();
    const units = useCarrierUnits();
    const { data: tariffs = [], isLoading, error, refetch } = useQuery({ queryKey: ['energy-tariffs'], queryFn: energyApi.tariffs });
    const { data: sites = [] } = useQuery({ queryKey: ['sites'], queryFn: () => sitesApi.getAll() });
    const calendars = useCalendars();
    const [edit, setEdit] = useState<Tariff | null>(null);
    const save = useMutation({
        mutationFn: (x: Tariff) => energyApi.saveTariff(x),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['energy-tariffs'] }); setEdit(null); toast.success(t('common.saved')); },
        onError: (e) => toast.error(apiError(e)),
    });
    const remove = async (x: Tariff) => {
        if (!(await confirmAction({ title: t('energy.settings.delete_ask', { name: x.name }), destructive: true }))) return;
        try {
            await energyApi.deleteTariff(x.id as number);
        } catch (e) { toast.error(apiError(e)); }
        void qc.invalidateQueries({ queryKey: ['energy-tariffs'] });
    };
    const day = (d: string) => dayText(d, lang, { day: 'numeric', month: 'short', year: 'numeric' });
    const validity = (x: Tariff) => (x.valid_from && x.valid_to ? `${day(x.valid_from)} – ${day(x.valid_to)}`
        : x.valid_from ? t('energy.settings.since', { day: day(x.valid_from) }) : x.valid_to ? t('energy.settings.until', { day: day(x.valid_to) }) : t('energy.settings.always'));
    const bySite = tariffs.some((x) => x.site_id);
    return (
        <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()}>
            {tariffs.length === 0 ? (
                <Card>
                    <EmptyState icon={SlidersHorizontal} title={t('settingsUx.kpi.no_tariffs')} description={t('settingsUx.kpi.no_tariffs_desc')}
                        action={admin && <Button onClick={() => setEdit(newTariff())}>{t('energy.settings.new_tariff')}</Button>} />
                </Card>
            ) : (
                <div className="space-y-4">
                    <ListHead help={t('energy.settings.tariffs_help')} add={admin ? t('energy.settings.new_tariff') : undefined} onAdd={() => setEdit(newTariff())} />
                    <div className="overflow-x-auto rounded-lg border bg-card">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('energy.settings.tariff')}</TableHead>
                                    <TableHead>{t('energy.carrier')}</TableHead>
                                    {bySite && <TableHead>{t('energy.site')}</TableHead>}
                                    <TableHead>{t('energy.settings.prices')}</TableHead>
                                    <TableHead className="text-right">{t('energy.settings.fixed')}</TableHead>
                                    <TableHead>{t('energy.settings.validity')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {tariffs.map((x) => (
                                    <TableRow key={x.id}>
                                        <TableCell>
                                            <span className="font-medium">{x.name}</span>
                                        </TableCell>
                                        <TableCell>{t(`energy.carriers.${x.carrier}`)}</TableCell>
                                        {bySite && <TableCell>{x.site_id ? sites.find((s) => s.id === x.site_id)?.name : t('energy.settings.all_sites')}</TableCell>}
                                        <TableCell>
                                            <div>
                                            <div className="flex flex-wrap gap-x-4 max-sm:justify-end xl:flex-nowrap">
                                                {Object.entries(x.prices).map(([k, v]) => (
                                                    <span key={k} className="whitespace-nowrap"><span className="text-muted-foreground">{k}</span> {fmt(v, 4, lang)}</span>
                                                ))}
                                                <span className="text-muted-foreground">€/{units[x.carrier] ?? ''}</span>
                                            </div>
                                            <span className="block text-xs text-muted-foreground">{calendars.find((c) => c.value === x.calendar)?.label ?? x.calendar}</span>
                                            </div>
                                        </TableCell>
                                        <TableCell className="text-right">{x.fixed_per_unit > 0 ? <Qty value={x.fixed_per_unit} decimals={4} unit={`€/${units[x.carrier] ?? ''}`} lang={lang} /> : <span className="text-muted-foreground">–</span>}</TableCell>
                                        <TableCell>
                                            <div className="whitespace-nowrap">{validity(x)}
                                                {x.valid_to && x.valid_to < localDay() && <StatusBadge tone="neutral" className="ml-2">{t('energy.settings.expired')}</StatusBadge>}</div>
                                        </TableCell>
                                        <TableCell>
                                            {admin && <RowActions label={x.name} actions={[
                                                { id: 'edit', label: t('common.edit'), onSelect: () => setEdit({ ...x }) },
                                                { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void remove(x) },
                                            ]} />}
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                </div>
            )}
            {edit && <TariffDialog initial={edit} calendars={calendars} sites={sites} saving={save.isPending} onSave={(x) => save.mutate(x)} onClose={() => setEdit(null)} />}
        </QueryState>
    );
}
