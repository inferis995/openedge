import { useCallback, useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Bell, ChevronDown, ChevronRight, Plus, Trash2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import { DialogFooter } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { ErrorState } from '@/components/ui/page-state';
import { PriorityLabel, type PriorityLevel } from '@/components/ui/priority-mark';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { InfoTip } from '@/components/verticals/kit';
import { tagsApi } from '@/api/tags';
import { alarmWorkflowApi } from '@/api/alarmWorkflow';
import { rulesApi } from '@/api/calc';
import type { TagAlarmRule as AlarmDefinition } from '@/api/alarms';
import { ALARM_TYPE_LABELS, NO_THRESHOLD_TYPES, HEALTH_TYPES } from '@/lib/alarmTypes';
import { formatLiveValue } from '@/lib/format';
import { startLoad } from '@/lib/startLoad';
import { cn } from '@/lib/utils';
import i18n from '@/i18n';
import { NumberInput } from './page/NumberInput';
import { WithUnit } from './page/WithUnit';

interface Props {
    tagId: number;
    dataType: string;
    unit?: string;
    decimals?: number;
    onSave?: () => void;
}

const SEVERITIES = ['info', 'warning', 'critical'] as const;
const SEVERITY_LEVEL: Record<string, PriorityLevel> = { critical: 1, warning: 2, info: 4 };

// Genera un messaggio default sensato in base alla condizione + valore-soglia.
const defaultMessage = (alarm_type: string, alias: string, threshold: number | null): string => {
    const what = alias || i18n.t('tagAlarms.msg_default_subject');
    const known = threshold !== null && !Number.isNaN(threshold);
    const gt = known ? ` (> ${threshold})` : '';
    const lt = known ? ` (< ${threshold})` : '';
    switch (alarm_type) {
        case 'bool_true':  return i18n.t('tagAlarms.msg_bool_true', { what });
        case 'bool_false': return i18n.t('tagAlarms.msg_bool_false', { what });
        case 'high':       return i18n.t('tagAlarms.msg_high', { what }) + gt;
        case 'low':        return i18n.t('tagAlarms.msg_low', { what }) + lt;
        case 'high_high':  return i18n.t('tagAlarms.msg_high_high', { what }) + gt;
        case 'low_low':    return i18n.t('tagAlarms.msg_low_low', { what }) + lt;
        case 'comm_loss':  return i18n.t('tagAlarms.msg_comm_loss', { what });
        case 'frozen':     return i18n.t('tagAlarms.msg_frozen', { what });
        default:           return i18n.t('tagAlarms.msg_generic', { what });
    }
};

/** The alarm conditions of a tag: one line each, opened to change it. */
export function TagAlarmsTab({ tagId, dataType, unit, decimals, onSave }: Props) {
    const { t } = useTranslation();
    const [alarms, setAlarms] = useState<AlarmDefinition[]>([]);
    const [isLoading, setIsLoading] = useState(true);
    const [isSaving, setIsSaving] = useState(false);
    const [loadError, setLoadError] = useState<unknown>(null);
    // The condition open for editing, one at a time.
    const [openIndex, setOpenIndex] = useState<number | null>(null);

    // Valore corrente del tag — mostrato in cima per dare all'operatore
    // un riferimento mentre imposta le soglie ("ora siamo a 47.2, soglia
    // alta a 80 è giusta?").
    const { data: current } = useQuery({
        queryKey: ['tag-current', tagId],
        queryFn: () => tagsApi.getCurrentValue(tagId),
        enabled: !!tagId,
        refetchInterval: 5_000,
    });

    // What a definition can name: the organization's escalation policies and
    // rules (suppression by design).
    const { data: policies = [] } = useQuery({ queryKey: ['alarm-policies'], queryFn: alarmWorkflowApi.policies });
    const { data: rules = [] } = useQuery({ queryKey: ['rules'], queryFn: rulesApi.list });

    const load = useCallback(async () => {
        if (!tagId) return;
        try {
            setAlarms((await tagsApi.getTagAlarms(tagId)) || []);
            setLoadError(null);
        } catch (err) {
            // Shown, and nothing to save: an empty list saved here would
            // delete the alarms that could not be read.
            console.error("Failed to fetch alarms", err);
            setLoadError(err);
        } finally {
            setIsLoading(false);
        }
    }, [tagId]);
    useEffect(() => { startLoad(load); }, [load]);

    const handleSave = async () => {
        // Validazione minima: condizioni non-bool richiedono soglia numerica.
        for (const [i, a] of alarms.entries()) {
            // A number that cannot be read says so in its own field.
            if ([a.threshold, a.deadband, a.delay_seconds, a.response_time_s].some(Number.isNaN)) {
                setOpenIndex(i);
                toast.error(t('tags.problem.bad_number'));
                return;
            }
            const needsThreshold = !NO_THRESHOLD_TYPES.has(a.alarm_type);
            if (needsThreshold && (a.threshold === null || a.threshold === undefined)) {
                setOpenIndex(i);
                toast.error(t('tagAlarms.threshold_missing', { condition: ALARM_TYPE_LABELS[a.alarm_type]?.label ?? a.alarm_type }));
                return;
            }
        }
        setIsSaving(true);
        try {
            await tagsApi.saveTagAlarms(tagId, alarms);
            toast.success(t('tagAlarms.saved'));
            onSave?.();
        } catch (err) {
            console.error("Failed to save alarms", err);
            toast.error(t('tagAlarms.save_failed'));
        } finally {
            setIsSaving(false);
        }
    };

    const addAlarm = () => {
        const defType = dataType === 'BOOL' ? 'bool_true' : 'high';
        const seedThreshold = dataType === 'BOOL' ? null : (typeof current?.value === 'number' ? current.value : 100);
        setAlarms([...alarms, {
            tag_id: tagId,
            alarm_type: defType,
            threshold: seedThreshold,
            deadband: 0,
            delay_seconds: 5,
            severity: 'warning',
            message: defaultMessage(defType, '', seedThreshold),
            enabled: true,
        }]);
        setOpenIndex(alarms.length);
    };

    const removeAlarm = (index: number) => {
        setAlarms(alarms.filter((_, i) => i !== index));
        setOpenIndex((o) => (o === null || o === index ? null : o > index ? o - 1 : o));
    };

    // Aggiornamento del singolo campo. Se cambia alarm_type o threshold,
    // ri-genera il messaggio default *solo se* l'operatore non l'ha già
    // editato a mano (i.e. il messaggio attuale combacia col default
    // calcolato dai valori precedenti — niente sovrascritture aggressive).
    const updateAlarm = (index: number, field: keyof AlarmDefinition, value: AlarmDefinition[keyof AlarmDefinition]) => {
        const cur = alarms[index];
        const newAlarm = { ...cur, [field]: value } as AlarmDefinition;

        const wasDefault = cur.message === defaultMessage(cur.alarm_type, '', cur.threshold);
        if (wasDefault && (field === 'alarm_type' || field === 'threshold')) {
            newAlarm.message = defaultMessage(newAlarm.alarm_type, '', newAlarm.threshold);
        }
        // Switching to/from BOOL types resets threshold appropriately
        if (field === 'alarm_type') {
            const hasNoThreshold = NO_THRESHOLD_TYPES.has(value as string);
            if (hasNoThreshold) newAlarm.threshold = null;
            else if (cur.threshold === null) newAlarm.threshold = typeof current?.value === 'number' ? current.value : 0;
        }

        const next = [...alarms];
        next[index] = newAlarm;
        setAlarms(next);
    };

    if (isLoading) {
        return (
            <div className="space-y-3" aria-busy="true">
                <span className="sr-only">{t('tagAlarms.loading')}</span>
                <Skeleton className="h-12 w-40" />
                <Skeleton className="h-32 w-full" />
            </div>
        );
    }
    if (loadError) return <ErrorState error={loadError} onRetry={() => { setIsLoading(true); void load(); }} />;

    const showValue = (v: unknown) => (v === null || v === undefined ? '–'
        : typeof v === 'boolean' ? (v ? 'On' : 'Off') : formatLiveValue(v, dataType === 'REAL' ? decimals : undefined));
    const withUnit = (v: unknown) => `${formatLiveValue(v)}${unit ? ` ${unit}` : ''}`;

    return (
        <div className="space-y-4">
            <div className="flex items-end justify-between gap-4">
                <div>
                    <p className="text-xs text-muted-foreground">{t('tagAlarms.current_value')}</p>
                    <p className="text-2xl font-semibold leading-tight">
                        {showValue(current?.value)}
                        {unit && current?.value != null && <span className="ml-1 text-base font-normal text-muted-foreground">{unit}</span>}
                    </p>
                </div>
                <Button onClick={addAlarm} variant="outline"><Plus size={16} aria-hidden /> {t('tagAlarms.add')}</Button>
            </div>

            {alarms.length === 0 ? (
                <EmptyState icon={Bell} title={t('tagAlarms.empty_title')} description={t('tagAlarms.empty_hint')} className="rounded-md border" />
            ) : (
                <ul className="divide-y rounded-md border">
                    {alarms.map((alarm, idx) => {
                        const meta = ALARM_TYPE_LABELS[alarm.alarm_type];
                        const needsThreshold = !NO_THRESHOLD_TYPES.has(alarm.alarm_type);
                        const isOpen = openIndex === idx;
                        const Chevron = isOpen ? ChevronDown : ChevronRight;
                        const name = meta?.label ?? alarm.alarm_type;
                        return (
                            <li key={idx}>
                                <div className="flex items-center gap-2 py-1 pr-2">
                                    <button type="button" aria-expanded={isOpen} onClick={() => setOpenIndex(isOpen ? null : idx)}
                                        className="flex min-h-12 min-w-0 flex-1 items-center gap-2 py-1.5 pl-2 text-left">
                                        <Chevron size={16} aria-hidden className="shrink-0 text-muted-foreground" />
                                        <span className={cn('min-w-0 flex-1', !alarm.enabled && 'text-muted-foreground')}>
                                            <span className="block text-sm font-medium">
                                                {needsThreshold && alarm.threshold !== null && !Number.isNaN(alarm.threshold) ? `${meta?.thresholdLabel} ${withUnit(alarm.threshold)}` : name}
                                            </span>
                                            <span className="line-clamp-1 text-xs text-muted-foreground">
                                                {t('tagAlarms.delay_short', { seconds: alarm.delay_seconds })}{alarm.message ? `, ${alarm.message}` : ''}
                                            </span>
                                        </span>
                                        <PriorityLabel level={SEVERITY_LEVEL[alarm.severity] ?? 4} active={alarm.enabled}>
                                            <span className="max-sm:sr-only">{t(`tagAlarms.level_${alarm.severity}`)}</span>
                                        </PriorityLabel>
                                    </button>
                                    <Switch className="ml-2" checked={alarm.enabled} onCheckedChange={(v) => updateAlarm(idx, 'enabled', v)}
                                        aria-label={`${t('tagAlarms.enabled')}, ${name}`} title={t('tagAlarms.enabled')} />
                                    <IconButton size="sm" icon={Trash2} label={t('tagAlarms.remove')} onClick={() => removeAlarm(idx)} />
                                </div>
                                {isOpen && (
                                    <AlarmFields
                                        alarm={alarm}
                                        unit={unit}
                                        isBool={dataType === 'BOOL'}
                                        policies={policies}
                                        rules={rules}
                                        onChange={(field, value) => updateAlarm(idx, field, value)}
                                    />
                                )}
                            </li>
                        );
                    })}
                </ul>
            )}

            {/* Pinned to the bottom of the dialog, as every dialog's actions:
                with several rules the button was a long scroll away. */}
            <DialogFooter>
                <Button onClick={() => void handleSave()} disabled={isSaving}>
                    {isSaving ? t('tagAlarms.saving') : t('tagAlarms.save')}
                </Button>
            </DialogFooter>
        </div>
    );
}

/** The fields of one alarm condition, and behind a title the ones of its rationalization. */
function AlarmFields({ alarm, unit, isBool, policies, rules, onChange }: {
    alarm: AlarmDefinition;
    unit?: string;
    isBool: boolean;
    policies: { id: number; name: string }[];
    rules: { id: number; name: string }[];
    onChange: (field: keyof AlarmDefinition, value: AlarmDefinition[keyof AlarmDefinition]) => void;
}) {
    const { t } = useTranslation();
    const [moreOpen, setMoreOpen] = useState(false);
    const wrong = (v: number | null | undefined) => Number.isNaN(v) && t('tags.problem.bad_number');
    const meta = ALARM_TYPE_LABELS[alarm.alarm_type];
    const needsThreshold = !NO_THRESHOLD_TYPES.has(alarm.alarm_type);
    const delayHelp = !HEALTH_TYPES.has(alarm.alarm_type) ? t('tagAlarms.delay_help', { seconds: alarm.delay_seconds })
        : t(alarm.alarm_type === 'comm_loss' ? 'tagAlarms.delay_help_comm_loss' : 'tagAlarms.delay_help_frozen', { seconds: alarm.delay_seconds || 60 });
    // Health conditions hold for every data type: they watch the link, not the value.
    const types = [...(isBool ? ['bool_true', 'bool_false'] : ['high', 'low', 'high_high', 'low_low']), 'comm_loss', 'frozen'];
    const tip = (field: string, text: string) => <InfoTip className="-my-1.5" label={t('tagAlarms.explain', { field })}>{text}</InfoTip>;

    return (
        <div className="space-y-4 border-t bg-muted/30 px-4 py-4">
            <div className="grid gap-4 sm:grid-cols-6">
                <Field label={t('tagAlarms.condition')} htmlFor="al-type" hint={meta?.helper} className={needsThreshold ? 'sm:col-span-4' : 'sm:col-span-6'}>
                    <Select value={alarm.alarm_type} onValueChange={(v) => onChange('alarm_type', v)}>
                        <SelectTrigger id="al-type"><SelectValue /></SelectTrigger>
                        <SelectContent>
                            {types.map((type) => <SelectItem key={type} value={type}>{ALARM_TYPE_LABELS[type].label}</SelectItem>)}
                        </SelectContent>
                    </Select>
                </Field>
                {needsThreshold && (
                    <Field label={meta?.thresholdLabel || t('tagAlarms.threshold')} htmlFor="al-threshold" error={wrong(alarm.threshold)} className="sm:col-span-2">
                        <WithUnit unit={unit}>
                            <NumberInput id="al-threshold" value={alarm.threshold} placeholder={t('tagAlarms.threshold_placeholder')} aria-invalid={!!wrong(alarm.threshold)}
                                onValueChange={(v) => onChange('threshold', v)} />
                        </WithUnit>
                    </Field>
                )}
                <Field label={t('tagAlarms.severity')} htmlFor="al-severity" className="sm:col-span-2">
                    <Select value={alarm.severity} onValueChange={(v) => onChange('severity', v)}>
                        <SelectTrigger id="al-severity"><SelectValue>{t(`tagAlarms.level_${alarm.severity}`)}</SelectValue></SelectTrigger>
                        <SelectContent>
                            {SEVERITIES.map((s) => <SelectItem key={s} value={s}>{t(`tagAlarms.severity_${s}`)}</SelectItem>)}
                        </SelectContent>
                    </Select>
                </Field>
                <Field label={t('tagAlarms.delay')} htmlFor="al-delay" error={wrong(alarm.delay_seconds)} className="sm:col-span-2" action={tip(t('tagAlarms.delay'), delayHelp)}>
                    <NumberInput id="al-delay" inputMode="numeric" value={alarm.delay_seconds} aria-invalid={!!wrong(alarm.delay_seconds)}
                        onValueChange={(v) => onChange('delay_seconds', Math.round(v ?? 0))} />
                </Field>
                {/* For a frozen value the deadband is the noise that does not count as movement. */}
                {(needsThreshold || alarm.alarm_type === 'frozen') && (
                    <Field label={t('tagAlarms.deadband')} htmlFor="al-deadband" error={wrong(alarm.deadband)} className="sm:col-span-2"
                        action={tip(t('tagAlarms.deadband'), t(alarm.alarm_type === 'frozen' ? 'tagAlarms.deadband_help_frozen' : 'tagAlarms.deadband_help', { value: formatLiveValue(alarm.deadband || 0) }))}>
                        <WithUnit unit={unit}>
                            <NumberInput id="al-deadband" value={alarm.deadband} placeholder={t('tagAlarms.deadband_placeholder')} aria-invalid={!!wrong(alarm.deadband)}
                                onValueChange={(v) => onChange('deadband', v ?? 0)} />
                        </WithUnit>
                    </Field>
                )}
                <Field label={t('tagAlarms.message')} htmlFor="al-message" hint={t('tagAlarms.message_help')} className="sm:col-span-6">
                    <Input id="al-message" value={alarm.message} placeholder={t('tagAlarms.message_placeholder')}
                        onChange={(e) => onChange('message', e.target.value)} />
                </Field>
            </div>

            <Collapsible open={moreOpen} onOpenChange={setMoreOpen}>
                <CollapsibleTrigger className="flex min-h-9 items-center gap-1.5 text-sm font-medium hover:underline">
                    {moreOpen ? <ChevronDown size={16} aria-hidden /> : <ChevronRight size={16} aria-hidden />}
                    {t('alarmwf.rat.title')}
                    {alarm.priority ? <span className="font-normal text-muted-foreground">P{alarm.priority}</span> : null}
                </CollapsibleTrigger>
                <CollapsibleContent className="grid gap-4 pt-3 sm:grid-cols-2">
                    <Field label={t('alarmwf.rat.priority')} htmlFor="al-priority">
                        <Select value={alarm.priority ? String(alarm.priority) : 'auto'} onValueChange={(v) => onChange('priority', v === 'auto' ? null : Number(v))}>
                            <SelectTrigger id="al-priority"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="auto">{t('alarmwf.rat.priority_auto')}</SelectItem>
                                {[1, 2, 3, 4].map((p) => <SelectItem key={p} value={String(p)}>{t(`alarmwf.priority.${p}`)}</SelectItem>)}
                            </SelectContent>
                        </Select>
                    </Field>
                    <Field label={t('alarmwf.rat.response_time')} htmlFor="al-response" error={wrong(alarm.response_time_s)}>
                        <NumberInput id="al-response" factor={60} value={alarm.response_time_s || null} aria-invalid={!!wrong(alarm.response_time_s)}
                            placeholder={t('alarmwf.rat.response_time_placeholder')}
                            onValueChange={(v) => onChange('response_time_s', v)} />
                    </Field>
                    {(['cause', 'consequence', 'corrective_action'] as const).map((f) => (
                        <Field key={f} label={t(`alarmwf.${f}`)} htmlFor={`al-${f}`} className="sm:col-span-2">
                            <Textarea id={`al-${f}`} rows={2} className="min-h-16" value={alarm[f] ?? ''} onChange={(e) => onChange(f, e.target.value)} />
                        </Field>
                    ))}
                    <Field label={t('alarmwf.rat.policy')} htmlFor="al-policy">
                        <Select value={alarm.escalation_policy_id ? String(alarm.escalation_policy_id) : 'auto'}
                            onValueChange={(v) => onChange('escalation_policy_id', v === 'auto' ? null : Number(v))}>
                            <SelectTrigger id="al-policy"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="auto">{t('alarmwf.rat.policy_auto')}</SelectItem>
                                {policies.map((p) => <SelectItem key={p.id} value={String(p.id)}>{p.name}</SelectItem>)}
                            </SelectContent>
                        </Select>
                    </Field>
                    <Field label={t('alarmwf.rat.suppress_rule')} htmlFor="al-suppress">
                        <Select value={alarm.suppress_rule_id ? String(alarm.suppress_rule_id) : 'none'}
                            onValueChange={(v) => onChange('suppress_rule_id', v === 'none' ? null : Number(v))}>
                            <SelectTrigger id="al-suppress"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="none">{t('alarmwf.rat.no_rule')}</SelectItem>
                                {rules.map((r) => <SelectItem key={r.id} value={String(r.id)}>{r.name}</SelectItem>)}
                            </SelectContent>
                        </Select>
                    </Field>
                    <label className="flex items-center gap-3 text-sm sm:col-span-2">
                        <Switch checked={!!alarm.ack_comment_required} onCheckedChange={(v) => onChange('ack_comment_required', v)} />
                        {t('alarmwf.rat.comment_required')}
                    </label>
                    <label className="flex items-center gap-3 text-sm sm:col-span-2">
                        <Switch checked={!!alarm.suppress_when_not_running} onCheckedChange={(v) => onChange('suppress_when_not_running', v)} />
                        {t('alarmwf.rat.suppress_not_running')}
                    </label>
                </CollapsibleContent>
            </Collapsible>
        </div>
    );
}
