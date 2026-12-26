import i18n from '@/i18n';
import type { Rule, RuleAction, RuleEventRow } from '@/api/calc';
import { severityTone, type StatusTone } from '@/lib/status';

export const SEVERITIES = ['info', 'warning', 'critical'] as const;

/** Product names: not translated. */
export const CHANNELS: { id: string; label: string }[] = [
    { id: 'email', label: 'Email' },
    { id: 'telegram', label: 'Telegram' },
    { id: 'slack', label: 'Slack' },
    { id: 'teams', label: 'Microsoft Teams' },
    { id: 'pagerduty', label: 'PagerDuty' },
];
const channelLabel = (id: string) => CHANNELS.find((c) => c.id === id)?.label ?? id;

// Actions that other modules write (diagnostics, sequences): not offered here.
type AnyAction = Omit<RuleAction, 'type'> & { type: string; sequence_id?: number; command?: string };

/** What an action does, in words. */
export function actionText(action: RuleAction, tagName: (id: number) => string): string {
    const a = action as AnyAction;
    const t = i18n.t.bind(i18n);
    const tag = a.tag_id ? tagName(a.tag_id) : '–';
    const what = () => {
        switch (a.type) {
            case 'write': return t('rulesPage.summary_write', { tag, value: String(a.value) });
            case 'alarm': return t(`rulesPage.summary_alarm${a.severity ? `_${a.severity}` : ''}`, { tag, defaultValue: t('rulesPage.summary_alarm', { tag }) });
            case 'notify': return a.channels?.length
                ? t('rulesPage.summary_notify', { channels: a.channels.map(channelLabel).join(', ') }) : t('rulesPage.summary_notify_all');
            case 'webhook': return a.webhook_id ? t('rulesPage.summary_webhook', { id: a.webhook_id }) : t('rulesPage.summary_webhook_all');
            case 'scene': return t(a.value === false ? 'rulesPage.summary_scene_off' : 'rulesPage.summary_scene', { id: a.scene_id });
            case 'fdd': return t('rulesPage.summary_fdd');
            case 'sequence': return t(a.command === 'abort' ? 'rulesPage.summary_sequence_abort' : 'rulesPage.summary_sequence', { id: a.sequence_id });
        }
        return a.type;
    };
    const when = a.type === 'alarm' || a.type === 'fdd' ? '' : a.when === 'cleared' ? t('rulesPage.on_clear') : a.when === 'both' ? t('rulesPage.on_both') : '';
    return [what(), when].filter(Boolean).join(', ');
}

/** The colour of a rule that is active: that of the most serious thing it raises. */
export function ruleTone(r: Pick<Rule, 'severity' | 'actions'>): StatusTone {
    const tones = [r.severity, ...r.actions.map((a) => a.severity)].map(severityTone);
    return (['critical', 'warning', 'info'] as const).find((x) => tones.includes(x)) ?? 'warning';
}

/** What an action did, as the server logged it (services/core-api/rules.go), in the user's language. */
export function outcomeText(o: NonNullable<RuleEventRow['outcome']>[number], tagName: (id: number) => string): string {
    const t = i18n.t.bind(i18n);
    const d = o.detail ?? '';
    if (o.type === 'throttled') return t('rulesPage.done.throttled');
    if (o.type === 'expired') return t('rulesPage.done.expired');
    if (!o.ok) return [t(`rulesPage.action_${o.type}`, { defaultValue: o.type }), d].filter(Boolean).join(': ');
    let m = /^alarm (\d+) (opened|cleared)$/.exec(d);
    if (m) return t(`rulesPage.done.alarm_${m[2]}`, { id: m[1] });
    m = /^wrote (.+) to tag (\d+)$/.exec(d);
    if (m) return t('rulesPage.done.wrote', { value: m[1], tag: tagName(Number(m[2])) });
    if (d === 'no alarm open') return t('rulesPage.done.no_alarm');
    if (o.type === 'notify') return t('rulesPage.done.notified');
    if (o.type === 'webhook') return t('rulesPage.done.webhook');
    if (o.type === 'fdd') return t('rulesPage.summary_fdd');
    return [t(`rulesPage.action_${o.type}`, { defaultValue: o.type }), d].filter(Boolean).join(': ');
}
