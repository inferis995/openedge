import { useId, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import { Field } from '@/components/ui/field';
import { NativeSelect } from '@/components/ui/native-select';
import { Segmented } from '@/components/ui/filters';
import { Switch } from '@/components/ui/switch';
import type { TrendAction } from '@/lib/trendState';
import type { Compare, TrendView } from '@/lib/trendView';

const COMPARE: Compare[] = ['off', 'prev', '1d', '7d', '1mo', '1y'];

/** How the chart is laid out and what is shown on it: in a panel on a desk, in a sheet on a phone. */
export function ViewOptions({ view, dispatch, today, forecast, allLimits, onAllLimits, forecastNote }: {
    view: TrendView;
    dispatch: (a: TrendAction) => void;
    /** The plant's date, YYYY-MM-DD: one compares with the past. */
    today: string;
    /** The organization has the forecasts. */
    forecast: boolean;
    allLimits: boolean;
    onAllLimits: (on: boolean) => void;
    /** Why a forecast that was asked for is not there. */
    forecastNote?: string;
}) {
    const { t } = useTranslation();
    const id = useId();
    const dated = !COMPARE.includes(view.compare);
    return (
        <div className="grid gap-4">
            <div className="grid gap-1.5">
                <span className="text-sm font-medium">{t('trendPage.layout')}</span>
                <Segmented label={t('trendPage.layout')} value={view.layout} onValueChange={layout => dispatch({ type: 'layout', layout })}
                    options={(['unit', 'pen', 'overlay'] as const).map(value => ({ value, label: t(`trendPage.layout_${value}`), title: t(`trendPage.layout_${value}_hint`) }))} />
            </div>
            <Field label={t('trendPage.compare')} htmlFor={`${id}-cmp`}>
                <NativeSelect id={`${id}-cmp`} className="w-full" value={dated ? 'date' : view.compare}
                    onChange={e => dispatch({ type: 'compare', mode: e.target.value === 'date' ? yesterday(today) : e.target.value as Compare })}>
                    {COMPARE.map(c => <option key={c} value={c}>{t(`trendPage.compare_${c}`)}</option>)}
                    <option value="date">{t('trendPage.compare_date')}</option>
                </NativeSelect>
            </Field>
            {dated && (
                <Field label={t('trendPage.compare_from')} htmlFor={`${id}-date`}>
                    <Input id={`${id}-date`} type="date" max={today} value={view.compare} onChange={e => { if (e.target.value) dispatch({ type: 'compare', mode: e.target.value as Compare }); }} />
                </Field>
            )}
            <div className="grid">
                <span className="pb-1 text-sm font-medium">{t('trendPage.show')}</span>
                <Option id={`${id}-limits`} label={t('trendPage.limits_all')} on={allLimits} onChange={onAllLimits} />
                <Option id={`${id}-alarms`} label={t('trendPage.alarms')} on={view.show.includes('alarms')} onChange={on => dispatch({ type: 'layer', layer: 'alarms', on })} />
                <Option id={`${id}-outages`} label={t('trendPage.outages')} on={view.show.includes('outages')} onChange={on => dispatch({ type: 'layer', layer: 'outages', on })} />
                <Option id={`${id}-notes`} label={t('trendPage.notes')} on={view.show.includes('notes')} onChange={on => dispatch({ type: 'layer', layer: 'notes', on })} />
                {forecast && <Option id={`${id}-fc`} label={t('trendPage.forecast')} on={view.forecast} onChange={on => dispatch({ type: 'forecast', on })} note={view.forecast ? forecastNote : undefined} />}
            </div>
        </div>
    );
}

function yesterday(today: string): Compare {
    return new Date(Date.parse(`${today}T00:00:00Z`) - 86400e3).toISOString().slice(0, 10) as Compare;
}

function Option({ id, label, on, onChange, note }: { id: string; label: ReactNode; on: boolean; onChange: (on: boolean) => void; note?: string }) {
    return (
        <div className="border-t py-1 first-of-type:border-t-0">
            <label htmlFor={id} className="flex min-h-8 cursor-pointer items-center justify-between gap-3 text-sm max-sm:min-h-11 pointer-coarse:min-h-11">
                {label}<Switch id={id} checked={on} onCheckedChange={onChange} />
            </label>
            {note && <p className="pb-1 text-xs text-muted-foreground">{note}</p>}
        </div>
    );
}
