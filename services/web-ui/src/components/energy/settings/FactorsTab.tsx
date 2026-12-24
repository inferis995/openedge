import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { RowActions } from '@/components/table/RowActions';
import { InfoTip } from '@/components/verticals/kit';
import { energyApi, type Factor } from '@/api/energy';
import { CARRIERS, FieldGroup, numOrNull, Qty, useCarrierUnits } from '@/components/energy/common';
import { apiError } from '@/lib/energyFormat';
import { cn } from '@/lib/utils';
import { ListHead, useLang } from './shared';

function FactorDialog({ initial, saving, onSave, onClose }: { initial: Factor; saving: boolean; onSave: (f: Factor) => void; onClose: () => void }) {
    const { t } = useTranslation();
    const units = useCarrierUnits();
    const [edit, setEdit] = useState(initial);
    const unit = units[edit.carrier] ?? '';
    const field = (k: 'kwh_per_unit' | 'primary_factor' | 'tep_per_unit' | 'co2_location_kg' | 'co2_market_kg', label: string, optional = false) => (
        <Field label={label} htmlFor={`fc-${k}`} optional={optional}>
            <Input id={`fc-${k}`} type="number" step="any" className="sm:w-40" value={edit[k] ?? ''}
                onChange={(e) => setEdit({ ...edit, [k]: numOrNull(e.target.value) ?? (k === 'co2_market_kg' ? null : 0) })} />
        </Field>
    );
    return (
        <Dialog open onOpenChange={(v) => !v && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{t(`energy.carriers.${edit.carrier}`)}, {edit.year}</DialogTitle></DialogHeader>
                <FieldGroup>
                    <Field label={t('energy.settings.factor_year')} htmlFor="fc-year">
                        <Input id="fc-year" type="number" className="sm:w-40" value={edit.year} onChange={(e) => setEdit({ ...edit, year: Number(e.target.value) })} />
                    </Field>
                    <Field label={t('energy.settings.scope')} htmlFor="fc-scope">
                        <NativeSelect id="fc-scope" className="w-full" value={edit.scope} onChange={(e) => setEdit({ ...edit, scope: Number(e.target.value) })}>
                            {[0, 1, 2].map((s) => <option key={s} value={s}>{t(`energy.settings.scopes.${s}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    {field('kwh_per_unit', t('energy.settings.kwh_per_unit', { unit }))}
                    {field('primary_factor', t('energy.settings.primary_factor'))}
                    {field('tep_per_unit', t('energy.settings.tep_per_unit', { unit }))}
                </FieldGroup>
                <FieldGroup title={t('energy.settings.co2_group', { unit })}>
                    {field('co2_location_kg', t('energy.settings.co2_location'))}
                    {field('co2_market_kg', t('energy.settings.co2_market'), true)}
                    <Field label={t('energy.settings.source')} htmlFor="fc-source" hint={t('energy.settings.source_hint')} className="sm:col-span-2">
                        <Textarea id="fc-source" rows={3} value={edit.source} onChange={(e) => setEdit({ ...edit, source: e.target.value })} />
                    </Field>
                </FieldGroup>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={saving} onClick={() => onSave(edit)}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** What a unit of each carrier is worth in kWh, primary energy, oil and CO₂, year by year. */
export function FactorsTab({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const lang = useLang();
    const qc = useQueryClient();
    const units = useCarrierUnits();
    const { data: factors = [], isLoading, error, refetch } = useQuery({ queryKey: ['energy-factors'], queryFn: energyApi.factors });
    const [edit, setEdit] = useState<Factor | null>(null);
    const [picked, setPicked] = useState<number | null>(null);
    const years = useMemo(() => [...new Set(factors.map((f) => f.year))].sort((a, b) => a - b), [factors]);
    const year = picked !== null && years.includes(picked) ? picked : years[years.length - 1];
    // The organization's own factor takes the place of the ready one.
    const rows = CARRIERS.map((c) => {
        const of = factors.filter((f) => f.carrier === c && f.year === year);
        return of.find((f) => f.org_id) ?? of[0];
    }).filter((f): f is Factor => !!f);
    const save = useMutation({
        mutationFn: (f: Factor) => energyApi.saveFactor(f),
        onSuccess: (f, sent) => { void qc.invalidateQueries({ queryKey: ['energy-factors'] }); setEdit(null); setPicked(f?.year ?? sent.year); toast.success(t('common.saved')); },
        onError: (e) => toast.error(apiError(e)),
    });
    const reset = async (f: Factor) => {
        try {
            await energyApi.deleteFactor(f.id as number);
        } catch (e) { toast.error(apiError(e)); }
        void qc.invalidateQueries({ queryKey: ['energy-factors'] });
    };
    return (
        <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()}>
            <div className="space-y-4">
                <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
                    <ListHead help={t('energy.settings.factors_help')} />
                    {years.length > 1 && <Segmented value={year} onValueChange={setPicked} label={t('energy.settings.factor_year')} options={years.map((y) => ({ value: y, label: y }))} />}
                </div>
                <div className="overflow-x-auto rounded-lg border bg-card">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('energy.carrier')}</TableHead>
                                <TableHead className="text-right">kWh</TableHead>
                                <TableHead className="text-right">{t('energy.settings.primary_factor')}</TableHead>
                                <TableHead className="text-right">{t('energy.settings.tep')}</TableHead>
                                <TableHead className="text-right">{t('energy.settings.co2_location')}</TableHead>
                                <TableHead className="text-right">{t('energy.settings.co2_market')}</TableHead>
                                <TableHead>{t('energy.settings.scope')}</TableHead>
                                <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {rows.map((f) => {
                                const per = units[f.carrier] ?? '';
                                const num = (v: number | null | undefined, decimals: number, unit?: string) => (v ? <Qty value={v} decimals={decimals} unit={unit} lang={lang} /> : <span className="text-muted-foreground">—</span>);
                                return (
                                    <TableRow key={f.id}>
                                        <TableCell>
                                            <div className="flex items-center gap-1">
                                                <span className="font-medium">{t(`energy.carriers.${f.carrier}`)}</span>
                                                {f.source && <InfoTip className="-my-1" label={t('energy.settings.source')}>{f.source}</InfoTip>}
                                                {f.org_id && <Badge variant="outline">{t('energy.settings.own')}</Badge>}
                                            </div>
                                        </TableCell>
                                        <TableCell className="text-right">{num(f.kwh_per_unit, 2, `/${per}`)}</TableCell>
                                        <TableCell className={cn('text-right', !f.primary_factor && 'max-sm:hidden!')}>{num(f.primary_factor, 2)}</TableCell>
                                        <TableCell className={cn('text-right', !f.tep_per_unit && 'max-sm:hidden!')}>{num(f.tep_per_unit, 6, `/${per}`)}</TableCell>
                                        <TableCell className={cn('text-right', !f.co2_location_kg && 'max-sm:hidden!')}>{num(f.co2_location_kg, 3, `kg/${per}`)}</TableCell>
                                        <TableCell className={cn('text-right', !f.co2_market_kg && 'max-sm:hidden!')}>{num(f.co2_market_kg, 3, `kg/${per}`)}</TableCell>
                                        <TableCell className={f.scope === 0 ? 'text-muted-foreground' : undefined}>{f.scope === 0 ? t('energy.settings.scopes.0') : `Scope ${f.scope}`}</TableCell>
                                        <TableCell>
                                            {admin && <RowActions label={`${t(`energy.carriers.${f.carrier}`)}, ${f.year}`} actions={[
                                                { id: 'override', label: t(f.org_id ? 'common.edit' : 'energy.settings.override'), onSelect: () => setEdit({ ...f, id: undefined }) },
                                                ...(f.org_id ? [{ id: 'reset', label: t('energy.settings.reset'), onSelect: () => void reset(f) }] : []),
                                            ]} />}
                                        </TableCell>
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                </div>
            </div>
            {edit && <FactorDialog initial={edit} saving={save.isPending} onSave={(f) => save.mutate(f)} onClose={() => setEdit(null)} />}
        </QueryState>
    );
}
