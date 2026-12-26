import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { X } from '@/components/icons';
import type { ActionType, ActionWhen, RuleAction } from '@/api/calc';
import { webhooksApi } from '@/api/webhooks';
import { automationApi } from '@/api/automation';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { Checkbox } from '@/components/ui/checkbox';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { CHANNELS, SEVERITIES, actionText } from './ruleText';
import { TagPicker } from './TagPicker';

const TYPES: ActionType[] = ['alarm', 'write', 'notify', 'webhook', 'scene'];
const WHEN: ActionWhen[] = ['active', 'cleared', 'both'];

/** A select of a few named choices. */
function Choice({ id, value, onChange, options, placeholder }: {
    id: string; value: string; onChange: (v: string) => void; options: { value: string; label: string }[]; placeholder?: string;
}) {
    return (
        <Select value={value} onValueChange={onChange}>
            <SelectTrigger id={id}><SelectValue placeholder={placeholder} /></SelectTrigger>
            <SelectContent>{options.map((o) => <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>)}</SelectContent>
        </Select>
    );
}

/** What a rule does when it fires and when it clears: one block per action. */
export function RuleActionsEditor({ actions, onChange, name, severity }: {
    actions: RuleAction[]; onChange: (a: RuleAction[]) => void;
    /** The rule's name and severity: what an action uses when it has none of its own. */
    name: string; severity: string;
}) {
    const { t } = useTranslation();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const orgId = useNavigationStore((s) => s.selectedOrgId) ?? useAuthStore.getState().user?.org_id ?? null;
    const { data: webhooks = [] } = useQuery({
        queryKey: ['webhooks', orgId],
        queryFn: () => webhooksApi.list(Number(orgId)),
        enabled: !!orgId && isAdmin && actions.some((a) => a.type === 'webhook'),
        retry: false,
    });
    const { data: scenes = [] } = useQuery({
        queryKey: ['automation-scenes', orgId],
        queryFn: automationApi.scenes,
        enabled: !!orgId,
        retry: false,
    });
    const patch = (i: number, p: Partial<RuleAction>) => onChange(actions.map((a, j) => (j === i ? { ...a, ...p } : a)));
    const severities = SEVERITIES.map((s) => ({ value: s, label: t(`rulesPage.severity_${s}`) }));

    if (actions.length === 0) return <p className="text-sm text-muted-foreground">{t('rulesPage.no_actions')}</p>;
    return (
        <ul className="divide-y rounded-md border">
            {actions.map((a, i) => {
                const id = (k: string) => `rule-action-${i}-${k}`;
                const remove = (
                    <IconButton icon={X} label={t('rulesPage.remove_action')} className="-mr-2 self-end"
                        onClick={() => onChange(actions.filter((_, j) => j !== i))} />
                );
                if (!TYPES.includes(a.type)) {
                    return (
                        <li key={i} className="flex items-center justify-between gap-3 p-4 text-sm">
                            <span><span className="block font-medium">{actionText(a, (n) => `t${n}`)}</span>
                                <span className="text-muted-foreground">{t('rulesPage.fixed_action')}</span></span>
                            {remove}
                        </li>
                    );
                }
                const webhookOptions = [{ value: '0', label: t('rulesPage.all_webhooks') }, ...webhooks.map((w) => ({ value: String(w.id), label: w.url }))];
                // The one already set must be readable even when the list is not.
                if (a.webhook_id && !webhooks.some((w) => w.id === a.webhook_id)) {
                    webhookOptions.push({ value: String(a.webhook_id), label: t('rulesPage.webhook_n', { id: a.webhook_id }) });
                }
                const sceneOptions = scenes.map((s) => ({ value: String(s.id), label: s.name }));
                if (a.scene_id && !scenes.some((s) => s.id === a.scene_id)) {
                    sceneOptions.push({ value: String(a.scene_id), label: t('rulesPage.scene_n', { id: a.scene_id }) });
                }
                return (
                    <li key={i} className="space-y-3 p-4">
                        <div className="flex gap-3">
                            <div className="grid min-w-0 flex-1 gap-3 sm:grid-cols-2">
                                <Field label={t('rulesPage.action_label')} htmlFor={id('type')}
                                    hint={a.type === 'alarm' ? t('rulesPage.alarm_when') : undefined}
                                    className={a.type === 'alarm' ? 'sm:col-span-2 sm:[&_button]:w-[calc(50%-0.375rem)]' : undefined}>
                                    <Choice id={id('type')} value={a.type} options={TYPES.map((x) => ({ value: x, label: t(`rulesPage.action_${x}`) }))}
                                        onChange={(v) => patch(i, { type: v as ActionType, ...(v === 'scene' ? { value: undefined } : {}) })} />
                                </Field>
                                {a.type !== 'alarm' && (
                                    <Field label={t('rulesPage.when_label')} htmlFor={id('when')}>
                                        <Choice id={id('when')} value={a.when ?? 'active'} options={WHEN.map((x) => ({ value: x, label: t(`rulesPage.when_${x}`) }))}
                                            onChange={(v) => patch(i, { when: v as ActionWhen })} />
                                    </Field>
                                )}
                            </div>
                            <div className="w-7 shrink-0">{remove}</div>
                        </div>
                        <div className="grid gap-3 sm:mr-10 sm:grid-cols-2">
                            {(a.type === 'write' || a.type === 'alarm') && (
                                <Field label={t(a.type === 'write' ? 'rulesPage.write_tag' : 'rulesPage.alarm_tag')} htmlFor={id('tag')}>
                                    <TagPicker id={id('tag')} value={a.tag_id} onChange={(tag) => patch(i, { tag_id: tag })} />
                                </Field>
                            )}
                            {a.type === 'write' && (
                                <Field label={t('rulesPage.write_value')} htmlFor={id('value')}>
                                    <Input id={id('value')} type="number" className="sm:w-32" value={typeof a.value === 'number' ? a.value : ''}
                                        onChange={(e) => patch(i, { value: e.target.value === '' ? undefined : Number(e.target.value) })} />
                                </Field>
                            )}
                            {(a.type === 'alarm' || a.type === 'notify') && (
                                <>
                                    <Field label={t('rulesPage.severity')} htmlFor={id('severity')}>
                                        <Choice id={id('severity')} value={a.severity || severity} options={severities} onChange={(v) => patch(i, { severity: v })} />
                                    </Field>
                                    <Field label={t('rulesPage.message')} optional htmlFor={id('message')} hint={t('rulesPage.message_hint')} className="sm:col-span-2">
                                        <Input id={id('message')} value={a.message ?? ''} placeholder={name} onChange={(e) => patch(i, { message: e.target.value })} />
                                    </Field>
                                </>
                            )}
                            {a.type === 'notify' && (
                                <fieldset className="space-y-1.5 sm:col-span-2">
                                    <legend className="mb-1.5 text-sm font-medium">{t('rulesPage.channels')}</legend>
                                    <div className="flex flex-wrap gap-x-5 gap-y-2 text-sm">
                                        {CHANNELS.map((ch) => (
                                            <label key={ch.id} className="flex items-center gap-2 max-sm:min-h-10">
                                                <Checkbox checked={(a.channels ?? []).includes(ch.id)}
                                                    onCheckedChange={(on) => patch(i, {
                                                        channels: on ? [...(a.channels ?? []), ch.id] : (a.channels ?? []).filter((x) => x !== ch.id),
                                                    })} />
                                                {ch.label}
                                            </label>
                                        ))}
                                    </div>
                                    <p className="text-xs text-muted-foreground">{t('rulesPage.channels_help')}</p>
                                </fieldset>
                            )}
                            {a.type === 'scene' && (
                                <>
                                    <Field label={t('rulesPage.scene')} htmlFor={id('scene')}>
                                        <Choice id={id('scene')} value={a.scene_id ? String(a.scene_id) : ''} placeholder={t('rulesPage.choose_scene')}
                                            options={sceneOptions} onChange={(v) => patch(i, { scene_id: Number(v) })} />
                                    </Field>
                                    <Field label={t('rulesPage.scene_do')} htmlFor={id('do')}>
                                        <Choice id={id('do')} value={a.value === false ? 'off' : 'on'} onChange={(v) => patch(i, { value: v === 'off' ? false : undefined })}
                                            options={[{ value: 'on', label: t('rulesPage.scene_activate') }, { value: 'off', label: t('rulesPage.scene_deactivate') }]} />
                                    </Field>
                                </>
                            )}
                            {a.type === 'webhook' && (
                                <Field label={t('rulesPage.webhook')} htmlFor={id('webhook')} className="sm:col-span-2">
                                    <Choice id={id('webhook')} value={String(a.webhook_id ?? 0)} options={webhookOptions}
                                        onChange={(v) => patch(i, { webhook_id: Number(v) || undefined })} />
                                </Field>
                            )}
                        </div>
                    </li>
                );
            })}
        </ul>
    );
}
