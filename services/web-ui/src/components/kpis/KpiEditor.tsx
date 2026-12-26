import { useEffect, useId, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { isAxiosError } from 'axios';
import { useTranslation } from 'react-i18next';
import { AGGREGATIONS, customKPIsApi, WINDOWS, type AggregationType, type CustomKPI, type CustomKPIRequest, type KPIPeriod } from '@/api/customKPIs';
import { tagsApi } from '@/api/tags';
import { FormSection } from '@/components/calc/FormSection';
import { TagOptions } from '@/components/tags/TagOptions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { formatApiError, showApiSuccess } from '@/lib/api-error-handler';
import { kpiPeriod } from '@/lib/kpi';
import { numberText, typedNumber } from '@/lib/typedNumber';

/** The periods of the list: a word, or the minutes of a rolling window. */
const periodKey = (k: Pick<CustomKPI, 'period' | 'window_minutes'>) => (k.period === 'rolling' ? String(k.window_minutes) : k.period);

const newKpi: CustomKPIRequest = {
    name: '', tag_id: 0, aggregation: 'avg', period: 'rolling', window_minutes: 1440, unit: '', multiplier: 1, good_when: 'up', target_value: null, active: true,
};

/** Makes a KPI, or changes one. Mounted anew for each. */
export function KpiEditor({ kpi, onClose }: { kpi: CustomKPI | null; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const queries = useQueryClient();
    const id = useId();
    const [k, setK] = useState<CustomKPIRequest>(kpi ?? newKpi);
    const [factor, setFactor] = useState(numberText(k.multiplier, i18n.language));
    const [target, setTarget] = useState(numberText(k.target_value, i18n.language));
    const [tried, setTried] = useState(false);
    const form = useRef<HTMLFormElement>(null);
    const set = <K extends keyof CustomKPIRequest>(key: K, v: CustomKPIRequest[K]) => setK((was) => ({ ...was, [key]: v }));

    const tags = useQuery({ queryKey: ['tags-with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
    const tag = tags.data?.find((x) => x.id === k.tag_id);
    // Texts can be counted and nothing else.
    const functions: readonly AggregationType[] = tag?.data_type === 'STRING' ? ['count'] : AGGREGATIONS;

    const times = typedNumber(factor, i18n.language), aim = typedNumber(target, i18n.language);
    const wrong = {
        name: k.name.trim() === '' ? t('customKpis.name_required') : undefined,
        tag: k.tag_id === 0 ? t('customKpis.tag_required') : undefined,
        factor: !times ? t('customKpis.multiplier_invalid') : undefined,
        target: aim === undefined ? t('customKpis.target_invalid') : undefined,
    };
    const save = useMutation({
        mutationFn: async () => {
            const body: CustomKPIRequest = {
                name: k.name.trim(), tag_id: k.tag_id, aggregation: k.aggregation, period: k.period, window_minutes: k.window_minutes,
                unit: k.unit.trim(), multiplier: times ?? 1, good_when: k.good_when, target_value: aim ?? null, active: k.active,
            };
            await (kpi ? customKPIsApi.update(kpi.id, body) : customKPIsApi.create(body));
        },
        // The dialog closes on a list that has the KPI and its value.
        onSuccess: async () => {
            void queries.invalidateQueries({ queryKey: ['dashboard-overview'] });
            await queries.invalidateQueries({ queryKey: ['custom-kpis'] });
            showApiSuccess(t(kpi ? 'customKpis.updated' : 'customKpis.created'));
            onClose();
        },
    });
    const taken = isAxiosError<{ code?: string }>(save.error) && save.error.response?.data?.code === 'name_taken';
    useEffect(() => {
        if (!save.error) return;
        const where = form.current?.querySelector<HTMLElement>('[aria-invalid="true"], [role="alert"]');
        where?.focus();
        where?.scrollIntoView?.({ block: 'nearest' });
    }, [save.error]);
    const pickTag = (tagId: number) => {
        const picked = tags.data?.find((x) => x.id === tagId);
        setK((was) => ({ ...was, tag_id: tagId, ...(picked?.data_type === 'STRING' && { aggregation: 'count' as const }) }));
    };
    const pickPeriod = (v: string) => {
        if (v === 'day' || v === 'week' || v === 'month') set('period', v);
        else setK((was) => ({ ...was, period: 'rolling' as KPIPeriod, window_minutes: Number(v) }));
    };
    const submit = () => {
        if (Object.values(wrong).every((w) => w === undefined)) {
            save.mutate();
            return;
        }
        flushSync(() => setTried(true));
        form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
    };
    // Without one of its own the figure has the unit of its tag, as long as it is the same quantity.
    const unit = k.unit.trim() || (times === 1 && k.aggregation !== 'count' && k.aggregation !== 'integral' ? tag?.eu_unit : '');
    const periodName = (minutes: number) => {
        const { key, count } = kpiPeriod('rolling', minutes);
        return t(key, { count });
    };
    const windows = [...new Set([...WINDOWS, k.window_minutes])].sort((a, b) => a - b);

    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t(kpi ? 'customKpis.edit_title' : 'customKpis.new_title')}</DialogTitle>
                    <DialogDescription>{t('customKpis.dialog_desc')}</DialogDescription>
                </DialogHeader>
                <form id={id} ref={form} noValidate className="space-y-5" onSubmit={(e) => { e.preventDefault(); submit(); }}>
                    <FormSection title={t('customKpis.part_calc')}>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field label={t('common.name')} htmlFor={`${id}-name`} error={taken ? t('customKpis.name_taken') : tried ? wrong.name : undefined} className="sm:col-span-2">
                                <Input id={`${id}-name`} value={k.name} aria-invalid={taken || (tried && !!wrong.name)} placeholder={t('customKpis.name_placeholder')}
                                    onChange={(e) => { set('name', e.target.value); save.reset(); }} />
                            </Field>
                            <Field label={t('customKpis.tag')} htmlFor={`${id}-tag`} error={tried ? wrong.tag : undefined} className="sm:col-span-2">
                                <NativeSelect id={`${id}-tag`} className="w-full" aria-invalid={tried && !!wrong.tag} value={k.tag_id || ''} onChange={(e) => pickTag(Number(e.target.value))}>
                                    <option value="" disabled>{t('customKpis.pick_tag')}</option>
                                    {k.tag_id !== 0 && !tag && <option value={k.tag_id}>{kpi?.tag_alias ?? k.tag_id}</option>}
                                    <TagOptions tags={tags.data ?? []} withUnit />
                                </NativeSelect>
                            </Field>
                            <Field label={t('customKpis.calculation')} htmlFor={`${id}-agg`} hint={t(`customKpis.agg_${k.aggregation}_hint`)}>
                                <NativeSelect id={`${id}-agg`} className="w-full" value={k.aggregation} onChange={(e) => set('aggregation', e.target.value as AggregationType)}>
                                    {functions.map((a) => <option key={a} value={a}>{t(`customKpis.agg_${a}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('customKpis.period')} htmlFor={`${id}-win`} hint={t(k.aggregation === 'last' ? 'customKpis.period_last_hint' : k.period === 'rolling' ? 'customKpis.period_rolling_hint' : 'customKpis.period_calendar_hint')}>
                                <NativeSelect id={`${id}-win`} className="w-full" value={periodKey(k)} onChange={(e) => pickPeriod(e.target.value)}>
                                    <option value="day">{t('customKpis.period_day')}</option>
                                    <option value="week">{t('customKpis.period_week')}</option>
                                    <option value="month">{t('customKpis.period_month')}</option>
                                    {windows.map((m) => <option key={m} value={m}>{periodName(m)}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('customKpis.multiplier')} htmlFor={`${id}-mult`} hint={t('customKpis.multiplier_hint')} error={wrong.factor}>
                                <Input id={`${id}-mult`} inputMode="decimal" className="w-32 text-right max-sm:w-full" aria-invalid={!!wrong.factor} value={factor} onChange={(e) => setFactor(e.target.value)} />
                            </Field>
                            <Field label={t('customKpis.unit')} htmlFor={`${id}-unit`} optional hint={t('customKpis.unit_hint')}>
                                <Input id={`${id}-unit`} className="w-32 max-sm:w-full" value={k.unit} onChange={(e) => set('unit', e.target.value)} placeholder={tag?.eu_unit} />
                            </Field>
                        </div>
                    </FormSection>
                    <FormSection title={t('customKpis.target')}>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field label={t('customKpis.good_when')} htmlFor={`${id}-good`}>
                                <NativeSelect id={`${id}-good`} className="w-full" value={k.good_when} onChange={(e) => set('good_when', e.target.value as 'up' | 'down')}>
                                    <option value="up">{t('customKpis.good_up')}</option>
                                    <option value="down">{t('customKpis.good_down')}</option>
                                </NativeSelect>
                            </Field>
                            <Field label={t(k.good_when === 'up' ? 'customKpis.at_least' : 'customKpis.at_most')} htmlFor={`${id}-target`} optional error={wrong.target}>
                                <div className="flex items-center gap-2">
                                    <Input id={`${id}-target`} inputMode="decimal" className="w-32 text-right max-sm:w-full" aria-invalid={!!wrong.target} value={target} onChange={(e) => setTarget(e.target.value)} />
                                    {unit && <span className="text-sm text-muted-foreground">{unit}</span>}
                                </div>
                            </Field>
                        </div>
                    </FormSection>
                    <div className="flex items-center gap-2.5 border-t pt-4">
                        <Switch id={`${id}-on`} checked={k.active} onCheckedChange={(v) => set('active', v)} />
                        <Label htmlFor={`${id}-on`} className="cursor-pointer">{t('customKpis.on_dashboard')}</Label>
                    </div>
                    <FormError>{save.error && !taken ? formatApiError(save.error).message : undefined}</FormError>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={save.isPending}>{t('common.cancel')}</Button>
                    <Button type="submit" form={id} disabled={save.isPending}>{t(kpi ? 'customKpis.save' : 'customKpis.create')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
