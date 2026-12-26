import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RowActions } from '@/components/table/RowActions';
import { InfoTip } from '@/components/verticals/kit';
import { energyApi, type Baseline, type EnPI, type Meter, type Variable } from '@/api/energy';
import { FieldGroup, numOrNull, Qty } from '@/components/energy/common';
import { useModelReason } from '@/components/energy/modelReason';
import { addDays, dayText } from '@/components/energy/period';
import { confirmAction } from '@/lib/confirm';
import { apiError, fmt } from '@/lib/energyFormat';
import { periodText } from '@/lib/verticals';
import { CheckList, ListHead, useLang } from './shared';

const useMeterItems = (meters: Meter[]) => {
    const { t } = useTranslation();
    return meters.map((m) => ({ id: m.id, name: m.name, note: t(`energy.carriers.${m.carrier}`) }));
};

function EnpiDialog({ initial, meters, vars, baselines, onSave, onClose }: {
    initial: EnPI; meters: Meter[]; vars: Variable[]; baselines: Baseline[]; onSave: (e: EnPI) => void; onClose: () => void;
}) {
    const { t } = useTranslation();
    const [enpi, setEnpi] = useState(initial);
    const [tried, setTried] = useState(false);
    const items = useMeterItems(meters);
    const errors = { name: !enpi.name.trim() && t('energy.settings.need_name'), meters: enpi.meter_ids.length === 0 && t('energy.settings.need_meter') };
    const save = () => {
        setTried(true);
        if (!errors.name && !errors.meters) onSave(enpi);
    };
    return (
        <Dialog open onOpenChange={(v) => !v && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{t(enpi.id ? 'energy.settings.edit_enpi' : 'energy.settings.new_enpi')}</DialogTitle></DialogHeader>
                <FieldGroup>
                    <Field label={t('energy.meters.name')} htmlFor="ep-name" error={tried && errors.name} className="sm:col-span-2">
                        <Input id="ep-name" value={enpi.name} onChange={(e) => setEnpi({ ...enpi, name: e.target.value })} />
                    </Field>
                    <Field label={t('energy.settings.enpi_meters')} error={tried && errors.meters} className="sm:col-span-2">
                        <CheckList items={items} value={enpi.meter_ids} onChange={(ids) => setEnpi({ ...enpi, meter_ids: ids })} label={t('energy.settings.enpi_meters')} empty={t('vx.energy.no_meters')} />
                    </Field>
                    <Field label={t('energy.settings.enpi_variable')} htmlFor="ep-var" hint={t('energy.settings.enpi_variable_hint')}>
                        <NativeSelect id="ep-var" className="w-full" value={enpi.variable_id ?? ''} onChange={(e) => setEnpi({ ...enpi, variable_id: numOrNull(e.target.value) })}>
                            <option value="">{t('energy.settings.none')}</option>
                            {vars.map((v) => <option key={v.id} value={v.id}>{v.name}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('energy.settings.unit')} htmlFor="ep-unit">
                        <Input id="ep-unit" className="sm:w-40" value={enpi.unit} placeholder="kWh/pz" onChange={(e) => setEnpi({ ...enpi, unit: e.target.value })} />
                    </Field>
                    <Field label={t('energy.baseline')} htmlFor="ep-base" className="sm:col-span-2">
                        <NativeSelect id="ep-base" className="w-full" value={enpi.baseline_id ?? ''} onChange={(e) => setEnpi({ ...enpi, baseline_id: numOrNull(e.target.value) })}>
                            <option value="">{t('energy.settings.none')}</option>
                            {baselines.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}
                        </NativeSelect>
                    </Field>
                </FieldGroup>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={save}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function BaselineDialog({ initial, meters, vars, onSave, onClose }: {
    initial: Baseline; meters: Meter[]; vars: Variable[]; onSave: (b: Baseline) => void; onClose: () => void;
}) {
    const { t } = useTranslation();
    const [bl, setBl] = useState(initial);
    const [tried, setTried] = useState(false);
    const items = useMeterItems(meters);
    const need = t('energy.settings.need_day');
    const errors = {
        name: !bl.name.trim() && t('energy.settings.need_name'), meters: bl.meter_ids.length === 0 && t('energy.settings.need_meter'),
        vars: bl.variable_ids.length > 6 && t('energy.settings.need_fewer'),
        from: !bl.train_from && need,
        to: !bl.train_to ? need : bl.train_to <= bl.train_from ? t('energy.settings.need_order')
            : !!bl.train_from && bl.train_to > addDays(bl.train_from, 3 * 366) && t('energy.settings.need_shorter'),
        // Left empty, the server takes the day after the reference period.
        report: !!bl.report_from && bl.report_from < bl.train_from && t('energy.settings.need_report'),
    };
    const save = () => {
        setTried(true);
        if (!Object.values(errors).some(Boolean)) onSave(bl);
    };
    return (
        <Dialog open onOpenChange={(v) => !v && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{t(bl.id ? 'energy.settings.edit_baseline' : 'energy.settings.new_baseline')}</DialogTitle></DialogHeader>
                <FieldGroup>
                    <Field label={t('energy.meters.name')} htmlFor="bl-name" error={tried && errors.name} className="sm:col-span-2">
                        <Input id="bl-name" value={bl.name} onChange={(e) => setBl({ ...bl, name: e.target.value })} />
                    </Field>
                    <Field label={t('energy.settings.enpi_meters')} error={tried && errors.meters} className="sm:col-span-2">
                        <CheckList items={items} value={bl.meter_ids} onChange={(ids) => setBl({ ...bl, meter_ids: ids })} label={t('energy.settings.enpi_meters')} empty={t('vx.energy.no_meters')} />
                    </Field>
                    <Field label={t('energy.settings.model_variables')} error={tried && errors.vars} className="sm:col-span-2">
                        <CheckList items={vars.map((v) => ({ id: v.id as number, name: v.name, note: v.unit }))} value={bl.variable_ids} onChange={(ids) => setBl({ ...bl, variable_ids: ids })}
                            label={t('energy.settings.variables')} empty={t('energy.settings.no_variables')} />
                    </Field>
                </FieldGroup>
                <FieldGroup title={t('energy.settings.train_period')}>
                    <Field label={t('energy.settings.train_from')} htmlFor="bl-from" error={tried && errors.from}>
                        <Input id="bl-from" type="date" value={bl.train_from} onChange={(e) => setBl({ ...bl, train_from: e.target.value })} />
                    </Field>
                    {/* People give the last day, the API wants the one after. */}
                    <Field label={t('energy.settings.train_to')} htmlFor="bl-to" error={tried && errors.to}>
                        <Input id="bl-to" type="date" value={bl.train_to ? addDays(bl.train_to, -1) : ''} onChange={(e) => setBl({ ...bl, train_to: e.target.value ? addDays(e.target.value, 1) : '' })} />
                    </Field>
                    <Field label={t('energy.settings.report_from')} htmlFor="bl-report" optional error={tried && errors.report} hint={t('energy.settings.report_hint')}>
                        <Input id="bl-report" type="date" value={bl.report_from} onChange={(e) => setBl({ ...bl, report_from: e.target.value })} />
                    </Field>
                </FieldGroup>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={save}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** The indicators of ISO 50001 and the models they are judged against. */
export function EnpiTab({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const lang = useLang();
    const reason = useModelReason();
    const qc = useQueryClient();
    const enpis = useQuery({ queryKey: ['energy-enpis'], queryFn: energyApi.enpis });
    const baselines = useQuery({ queryKey: ['energy-baselines'], queryFn: energyApi.baselines });
    const { data: meters = [] } = useQuery({ queryKey: ['energy-meters'], queryFn: energyApi.meters });
    const { data: vars = [] } = useQuery({ queryKey: ['energy-variables'], queryFn: energyApi.variables });
    const [enpi, setEnpi] = useState<EnPI | null>(null);
    const [bl, setBl] = useState<Baseline | null>(null);
    const refresh = () => {
        void qc.invalidateQueries({ queryKey: ['energy-enpis'] });
        void qc.invalidateQueries({ queryKey: ['energy-baselines'] });
    };
    const saveEnPI = async (e: EnPI) => {
        try { await energyApi.saveEnPI(e); setEnpi(null); refresh(); toast.success(t('common.saved')); } catch (err) { toast.error(apiError(err)); }
    };
    const saveBl = async (b: Baseline) => {
        try {
            const out = await energyApi.saveBaseline(b);
            setBl(null);
            refresh();
            if (out.accepted) toast.success(t('energy.settings.model_ok')); else toast.warning(t('energy.settings.model_not_ok'), { description: reason(out.reason) });
        } catch (e) { toast.error(apiError(e)); }
    };
    const remove = async (name: string, del: () => Promise<void>) => {
        if (!(await confirmAction({ title: t('energy.settings.delete_ask', { name }), destructive: true }))) return;
        try { await del(); refresh(); } catch (err) { toast.error(apiError(err)); }
    };
    const meterNames = (ids: number[]) => ids.map((id) => meters.find((m) => m.id === id)?.name ?? `#${id}`).join(', ');
    const none = <span className="text-muted-foreground">–</span>;
    const formula = (b: Baseline) => b.model && [
        fmt(b.model.intercept, 2, lang),
        ...b.model.coef.map((c, i) => `${c < 0 ? '−' : '+'} ${fmt(Math.abs(c), 3, lang)} × ${vars.find((v) => v.id === b.variable_ids[i])?.name ?? `x${i + 1}`}`),
    ].join(' ');
    const list = enpis.data ?? [];
    const models = baselines.data ?? [];
    return (
        <QueryState isLoading={enpis.isLoading || baselines.isLoading} error={enpis.error ?? baselines.error} onRetry={refresh}>
            <div className="space-y-8">
                <section className="space-y-4">
                    <ListHead title={t('vx.energy.enpi')} help={t('energy.settings.enpi_help')} add={admin ? t('energy.settings.new_enpi') : undefined}
                        onAdd={() => setEnpi({ name: '', description: '', meter_ids: [], variable_id: null, unit: '', baseline_id: null })} />
                    <div className="overflow-x-auto rounded-lg border bg-card">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('energy.settings.enpi')}</TableHead>
                                    <TableHead>{t('energy.settings.unit')}</TableHead>
                                    <TableHead>{t('energy.settings.enpi_meters')}</TableHead>
                                    <TableHead>{t('energy.settings.enpi_variable')}</TableHead>
                                    <TableHead>{t('energy.baseline')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {list.length === 0 && (
                                    <TableRow className="hover:bg-transparent"><TableCell colSpan={6} className="h-20 text-center text-muted-foreground">{t('vx.energy.no_enpi')}</TableCell></TableRow>
                                )}
                                {list.map((e) => (
                                    <TableRow key={e.id}>
                                        <TableCell className="font-medium">{e.name}</TableCell>
                                        <TableCell>{e.unit || none}</TableCell>
                                        <TableCell>{meterNames(e.meter_ids)}</TableCell>
                                        <TableCell>{vars.find((v) => v.id === e.variable_id)?.name ?? none}</TableCell>
                                        <TableCell>{models.find((b) => b.id === e.baseline_id)?.name ?? none}</TableCell>
                                        <TableCell>
                                            {admin && <RowActions label={e.name} actions={[
                                                { id: 'edit', label: t('common.edit'), onSelect: () => setEnpi({ ...e }) },
                                                { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void remove(e.name, () => energyApi.deleteEnPI(e.id as number)) },
                                            ]} />}
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                </section>
                <section className="space-y-4">
                    <ListHead title={t('energy.settings.baselines')} help={t('energy.baseline_help')} main={false} add={admin ? t('energy.settings.new_baseline') : undefined}
                        onAdd={() => setBl({ name: '', meter_ids: [], variable_ids: [], train_from: '', train_to: '', report_from: '' })} />
                    <div className="overflow-x-auto rounded-lg border bg-card">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('energy.baseline')}</TableHead>
                                    <TableHead>{t('energy.settings.train_period')}</TableHead>
                                    <TableHead>{t('energy.settings.model')}</TableHead>
                                    <TableHead className="text-right">R²</TableHead>
                                    <TableHead className="text-right">CV(RMSE)</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {models.length === 0 && (
                                    <TableRow className="hover:bg-transparent"><TableCell colSpan={6} className="h-20 text-center text-muted-foreground">{t('energy.no_baselines')}</TableCell></TableRow>
                                )}
                                {models.map((b) => (
                                    <TableRow key={b.id}>
                                        <TableCell>
                                            <div><span className="font-medium">{b.name}</span><span className="block text-xs text-muted-foreground">{meterNames(b.meter_ids)}</span></div>
                                        </TableCell>
                                        <TableCell>
                                            <div>{periodText({ from: b.train_from, to: b.train_to }, lang)}
                                                <span className="block text-xs text-muted-foreground">{t('energy.settings.compared_from', { day: dayText(b.report_from, lang, { day: 'numeric', month: 'short', year: 'numeric' }) })}</span></div>
                                        </TableCell>
                                        <TableCell>
                                            <div className="space-y-0.5">
                                                <StatusBadge tone={b.accepted ? 'good' : 'warning'}>{t(b.accepted ? 'energy.settings.accepted' : 'energy.settings.rejected')}</StatusBadge>
                                                {b.model && <span className="block text-xs">{formula(b)}, {t('energy.settings.on_days', { count: b.model.n })}</span>}
                                                {!b.accepted && b.reason && <span className="block text-xs text-muted-foreground">{reason(b.reason)}</span>}
                                            </div>
                                        </TableCell>
                                        <TableCell className="text-right">{b.model ? fmt(b.model.r2, 3, lang) : none}</TableCell>
                                        <TableCell className="text-right">{b.model ? <Qty value={b.model.cv_rmse * 100} unit="%" lang={lang} /> : none}</TableCell>
                                        <TableCell>
                                            {admin && <RowActions label={b.name} actions={[
                                                { id: 'edit', label: t('energy.settings.refit'), onSelect: () => setBl({ ...b }) },
                                                { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void remove(b.name, () => energyApi.deleteBaseline(b.id as number)) },
                                            ]} />}
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                    {models.length > 0 && <p className="flex items-center gap-1 text-sm text-muted-foreground">{t('energy.settings.quality_help')}<InfoTip className="-my-1" label="R², CV(RMSE)">{t('vx.energy.kpi.model')}</InfoTip></p>}
                </section>
            </div>
            {enpi && <EnpiDialog initial={enpi} meters={meters} vars={vars} baselines={models} onSave={(e) => void saveEnPI(e)} onClose={() => setEnpi(null)} />}
            {bl && <BaselineDialog initial={bl} meters={meters} vars={vars} onSave={(b) => void saveBl(b)} onClose={() => setBl(null)} />}
        </QueryState>
    );
}
