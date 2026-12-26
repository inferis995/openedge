import { useId } from 'react';
import { useTranslation } from 'react-i18next';

import type { PeriodSpec } from '@/api/reports';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { dayAfter, periodProblem } from './shared';

/** The stretch of time a report covers: a day, a week, a month, or two dates. */
export default function PeriodFields({ value, onChange, checked }: {
    value: PeriodSpec;
    onChange: (p: PeriodSpec) => void;
    /** Marks what is wrong with the dates. */
    checked: boolean;
}) {
    const { t } = useTranslation();
    const id = useId();
    const wrong = checked ? periodProblem(value) : undefined;
    const noStart = wrong === 'from', noEnd = !!wrong && !value.to, wrongEnd = noEnd || wrong === 'order' || wrong === 'long';
    return (
        <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('scheduledReports.schedule.period')} htmlFor={`${id}-kind`}>
                <NativeSelect id={`${id}-kind`} className="w-full" value={value.kind} onChange={(e) => onChange({ ...value, kind: e.target.value as PeriodSpec['kind'] })}>
                    {(['day', 'week', 'month', 'custom'] as const).map((k) => <option key={k} value={k}>{t(`scheduledReports.period.${k}`)}</option>)}
                </NativeSelect>
            </Field>
            {value.kind === 'custom' ? (
                <div className="grid grid-cols-2 gap-3 sm:col-span-2 sm:gap-4">
                    <Field label={t('scheduledReports.period.from')} htmlFor={`${id}-from`} error={noStart ? t('scheduledReports.problem.date') : undefined}>
                        <Input id={`${id}-from`} type="date" value={value.from ?? ''} aria-invalid={noStart} onChange={(e) => onChange({ ...value, from: e.target.value })} />
                    </Field>
                    {/* The last day chosen is in the report: the period ends as it does. */}
                    <Field label={t('scheduledReports.period.to')} htmlFor={`${id}-to`}
                        error={wrongEnd ? t(`scheduledReports.problem.${noEnd ? 'date' : wrong}`) : undefined}>
                        <Input id={`${id}-to`} type="date" value={dayAfter(value.to ?? '', -1)} aria-invalid={wrongEnd}
                            onChange={(e) => onChange({ ...value, to: dayAfter(e.target.value, 1) })} />
                    </Field>
                </div>
            ) : (
                <Field label={t('scheduledReports.period.which')} htmlFor={`${id}-offset`}>
                    <NativeSelect id={`${id}-offset`} className="w-full" value={value.offset} onChange={(e) => onChange({ ...value, offset: Number(e.target.value) })}>
                        <option value={-1}>{t('scheduledReports.period.previous')}</option>
                        <option value={0}>{t('scheduledReports.period.current')}</option>
                    </NativeSelect>
                </Field>
            )}
        </div>
    );
}
