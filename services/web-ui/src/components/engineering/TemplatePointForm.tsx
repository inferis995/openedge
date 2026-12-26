import { useRef } from 'react';
import { useTranslation } from 'react-i18next';
import type { TemplateAlarm, TemplatePoint } from '@/api/engineering';
import { Fold, ToggleRow } from '@/components/gateways/formParts';
import { Plus, X } from '@/components/icons';
import { NumberInput } from '@/components/tags/page/NumberInput';
import { problemText } from '@/components/tags/tagFields';
import { TagConfigForm } from '@/components/tags/page/TagConfigForm';
import { WithUnit } from '@/components/tags/page/WithUnit';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { pointTag, withTag, type PointProblems } from './templatePoint';
import { WordsInput } from './WordsInput';

const ON_BOOL: TemplateAlarm['type'][] = ['bool_true', 'bool_false'];
const ON_NUMBER: TemplateAlarm['type'][] = ['high_high', 'high', 'low', 'low_low'];
const SEVERITIES = ['info', 'warning', 'critical'] as const;

/** One point of a template: its role, then the settings of the tag it makes. */
export function TemplatePointForm({ point, protocol, problems, onChange }: {
    point: TemplatePoint;
    protocol: string;
    problems: PointProblems | null;
    onChange: (p: TemplatePoint) => void;
}) {
    const { t } = useTranslation();
    const nameRef = useRef<HTMLInputElement>(null);
    const tag = pointTag(point);
    const alarms = point.alarms ?? [];
    const free = (tag.data_type === 'BOOL' ? ON_BOOL : tag.data_type === 'STRING' ? [] : ON_NUMBER).filter((type) => !alarms.some((a) => a.type === type));
    const setAlarm = (i: number, patch: Partial<TemplateAlarm>) => onChange({ ...point, alarms: alarms.map((a, k) => (k === i ? { ...a, ...patch } : a)) });
    const added = (): TemplateAlarm => ({ type: free[0], severity: 'warning', ...(ON_NUMBER.includes(free[0]) && { threshold: 0 }) });

    return (
        <div className="space-y-5">
            <Field label={t('engineering.field.role')} htmlFor="point-role" hint={t('engineering.template.role_hint')} error={problems?.role && t(`engineering.problem.${problems.role}`, { value: point.role })}>
                <Input id="point-role" value={point.role} maxLength={64} className="font-mono" autoComplete="off" spellCheck={false} aria-invalid={!!problems?.role} onChange={(e) => onChange({ ...point, role: e.target.value })} />
            </Field>
            <p className="text-sm text-muted-foreground">{t('engineering.template.patterns')}</p>
            <TagConfigForm tag={tag} patch={(p) => onChange(withTag(point, p))} problems={problems?.tag ?? {}} nameRef={nameRef}
                gateway={{ driver_type: protocol as never, connection_config: { writes_enabled: true } as never }} />
            <div className="-mt-5 border-b">
                <Fold title={t('engineering.field.alarms')} keepOpen={problems?.delays.some(Boolean)} summary={alarms.length ? alarms.map((a) => t(`alarmTypes.${a.type}.label`)).join(', ') : t('engineering.template.no_alarms')}>
                    <ul className="space-y-4">
                        {alarms.map((a, i) => (
                            <li key={a.type} className="grid grid-cols-2 gap-x-4 gap-y-3 rounded-md border p-3 sm:grid-cols-[minmax(0,1.6fr)_1fr_1fr]">
                                <div className="col-span-full flex items-start gap-2">
                                    <Field label={t('engineering.alarm.type')} htmlFor={`alarm-type-${i}`} className="flex-1">
                                        <NativeSelect id={`alarm-type-${i}`} className="w-full" value={a.type} onChange={(e) => setAlarm(i, { type: e.target.value as TemplateAlarm['type'] })}>
                                            {[a.type, ...free].map((type) => <option key={type} value={type}>{t(`alarmTypes.${type}.label`)}</option>)}
                                        </NativeSelect>
                                    </Field>
                                    <IconButton icon={X} className="mt-6" label={t('engineering.alarm.remove')} onClick={() => onChange({ ...point, alarms: alarms.filter((_, k) => k !== i) })} />
                                </div>
                                {!ON_BOOL.includes(a.type) && (
                                    <Field label={t(`alarmTypes.${a.type}.threshold`)} htmlFor={`alarm-threshold-${i}`}>
                                        <WithUnit unit={tag.eu_unit}><NumberInput id={`alarm-threshold-${i}`} value={a.threshold} onValueChange={(v) => setAlarm(i, { threshold: v ?? undefined })} /></WithUnit>
                                    </Field>
                                )}
                                <Field label={t('engineering.alarm.delay')} htmlFor={`alarm-delay-${i}`} error={problemText(t, problems?.delays[i])}>
                                    <WithUnit unit="s"><NumberInput id={`alarm-delay-${i}`} value={a.delay_s ?? 0} aria-invalid={!!problems?.delays[i]} onValueChange={(v) => setAlarm(i, { delay_s: v ?? undefined })} /></WithUnit>
                                </Field>
                                <Field label={t('engineering.alarm.severity')} htmlFor={`alarm-severity-${i}`}>
                                    <NativeSelect id={`alarm-severity-${i}`} className="w-full" value={a.severity ?? 'warning'} onChange={(e) => setAlarm(i, { severity: e.target.value as TemplateAlarm['severity'] })}>
                                        {SEVERITIES.map((s) => <option key={s} value={s}>{t(`rulesPage.severity_${s}`)}</option>)}
                                    </NativeSelect>
                                </Field>
                                <Field label={t('engineering.alarm.message')} htmlFor={`alarm-message-${i}`} optional className="col-span-full">
                                    <Input id={`alarm-message-${i}`} value={a.message ?? ''} onChange={(e) => setAlarm(i, { message: e.target.value || undefined })} />
                                </Field>
                            </li>
                        ))}
                    </ul>
                    {free.length > 0
                        ? <Button type="button" variant="outline" size="sm" onClick={() => onChange({ ...point, alarms: [...alarms, added()] })}><Plus size={16} aria-hidden /> {t('engineering.alarm.add')}</Button>
                        : alarms.length === 0 && <p className="text-sm text-muted-foreground">{t('engineering.alarm.not_text')}</p>}
                </Fold>
                <Fold title={t('engineering.template.more')} summary={t(point.optional ? 'engineering.template.is_optional' : 'engineering.template.is_required')}>
                    <ToggleRow label={t('engineering.template.optional')} hint={t('engineering.template.optional_hint')} checked={!!point.optional} onChange={(v) => onChange({ ...point, optional: v || undefined })} />
                    <Field label={t('engineering.field.haystack')} htmlFor="point-haystack" optional hint={t('engineering.template.haystack_hint')}>
                        <WordsInput id="point-haystack" words={point.haystack} onWordsChange={(haystack) => onChange({ ...point, haystack })} />
                    </Field>
                </Fold>
            </div>
        </div>
    );
}
