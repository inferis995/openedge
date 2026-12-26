import { useCallback, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus } from '@/components/icons';
import { formatMs, parseDuration, rulesApi, type Rule, type RuleAction, type RuleRequest } from '@/api/calc';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { InfoTip } from '@/components/verticals/kit';
import { RuleBuilder } from './ExpressionBuilder';
import { ExpressionEditor } from './ExpressionEditor';
import { FormSection } from './FormSection';
import { RuleActionsEditor } from './RuleActionsEditor';
import { SEVERITIES } from './ruleText';

interface Draft {
    name: string;
    description: string;
    condition: string;
    clear_condition: string;
    forText: string;
    clearForText: string;
    throttleText: string;
    severity: string;
    enabled: boolean;
    actions: RuleAction[];
}

const compact = (ms: number) => formatMs(ms).replace(/ /g, '');

const draftOf = (r: Rule | null): Draft => r ? {
    name: r.name, description: r.description, condition: r.condition, clear_condition: r.clear_condition,
    forText: compact(r.for_ms), clearForText: compact(r.clear_for_ms), throttleText: compact(r.throttle_ms),
    severity: r.severity, enabled: r.enabled, actions: r.actions.map((a) => ({ ...a })),
} : {
    name: '', description: '', condition: '', clear_condition: '', forText: '0', clearForText: '0', throttleText: '0',
    severity: 'warning', enabled: true, actions: [],
};

/** A new rule, or one to change: mounted when it opens, so it always starts from what is saved. */
export function RuleFormDialog({ editing, onClose }: { editing: Rule | null; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [draft, setDraft] = useState<Draft>(() => draftOf(editing));
    const [condOk, setCondOk] = useState(false);
    const [clearOk, setClearOk] = useState(true);
    // New rules open on the guided builder, saved ones on their condition.
    const [condTab, setCondTab] = useState<'builder' | 'expression'>(editing ? 'expression' : 'builder');
    const set = <K extends keyof Draft>(k: K, v: Draft[K]) => setDraft((d) => ({ ...d, [k]: v }));

    const forMs = parseDuration(draft.forText);
    const clearForMs = parseDuration(draft.clearForText);
    const throttleMs = parseDuration(draft.throttleText);
    const actionsValid = draft.actions.every((a) =>
        (a.type !== 'write' || (a.tag_id && a.value !== undefined && a.value !== null && !Number.isNaN(a.value)))
        && (a.type !== 'alarm' || a.tag_id)
        && (a.type !== 'scene' || a.scene_id));
    const missing = [
        draft.name.trim() === '' && t('rulesPage.name'),
        (draft.condition.trim() === '' || !condOk) && t('rulesPage.condition'),
        draft.clear_condition.trim() !== '' && !clearOk && t('rulesPage.clear_condition'),
        forMs === null && t('rulesPage.for_label'),
        clearForMs === null && t('rulesPage.clear_for_label'),
        throttleMs === null && t('rulesPage.throttle_label'),
        !actionsValid && t('rulesPage.actions'),
    ].filter(Boolean);
    const valid = missing.length === 0;

    const testCond = useCallback(async (expr: string) => (await rulesApi.test(expr)).condition, []);

    const save = useMutation({
        mutationFn: async () => {
            const body: RuleRequest = {
                name: draft.name.trim(), template: editing?.template, description: draft.description, condition: draft.condition,
                clear_condition: draft.clear_condition, for_ms: forMs ?? 0, clear_for_ms: clearForMs ?? 0,
                throttle_ms: throttleMs ?? 0, severity: draft.severity, enabled: draft.enabled, actions: draft.actions,
            };
            return editing ? rulesApi.update(editing.id, body) : rulesApi.create(body);
        },
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['rules'] });
            showApiSuccess(t('rulesPage.saved'));
            onClose();
        },
        onError: (e) => showApiError(e, t('rulesPage.save_failed')),
    });

    const duration = (k: 'forText' | 'clearForText' | 'throttleText', label: string, parsed: number | null) => (
        <Field label={t(label)} htmlFor={`rule-${k}`} hint={t('exprBuilder.duration_hint')}
            action={k === 'throttleText' && <InfoTip label={t(label)} className="-my-1.5 self-center">{t('rulesPage.throttle_help')}</InfoTip>}>
            <Input id={`rule-${k}`} value={draft[k]} placeholder="5m" aria-invalid={parsed === null} onChange={(e) => set(k, e.target.value)} />
        </Field>
    );

    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-3xl">
                <DialogHeader>
                    <DialogTitle>{editing ? t('rulesPage.edit_title') : t('rulesPage.new_title')}</DialogTitle>
                    <DialogDescription>{t('rulesPage.dialog_desc')}</DialogDescription>
                </DialogHeader>
                <div className="space-y-5">
                    <FormSection>
                        <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_12rem]">
                            <Field label={t('rulesPage.name')} htmlFor="rule-name">
                                <Input id="rule-name" value={draft.name} onChange={(e) => set('name', e.target.value)} placeholder={t('coreTables.rules.name_ph')} />
                            </Field>
                            <Field label={t('rulesPage.severity')} htmlFor="rule-severity">
                                <Select value={draft.severity} onValueChange={(v) => set('severity', v)}>
                                    <SelectTrigger id="rule-severity"><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        {SEVERITIES.map((s) => <SelectItem key={s} value={s}>{t(`rulesPage.severity_${s}`)}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </Field>
                            <Field label={t('calcPage.description')} optional htmlFor="rule-desc" className="sm:col-span-2">
                                <Input id="rule-desc" value={draft.description} onChange={(e) => set('description', e.target.value)} />
                            </Field>
                        </div>
                    </FormSection>

                    <FormSection title={t('rulesPage.section_when')}>
                        <Tabs value={condTab} onValueChange={(v) => setCondTab(v as 'builder' | 'expression')}>
                            <TabsList>
                                <TabsTrigger value="builder" data-testid="builder-tab">{t('exprBuilder.tab_builder')}</TabsTrigger>
                                <TabsTrigger value="expression">{t('exprBuilder.tab_expression')}</TabsTrigger>
                            </TabsList>
                            <TabsContent value="builder">
                                <RuleBuilder test={testCond} onApply={(r) => {
                                    setDraft((d) => ({ ...d, condition: r.condition, clear_condition: r.clearCondition || d.clear_condition, forText: r.forText }));
                                    setCondTab('expression');
                                }} />
                            </TabsContent>
                            <TabsContent value="expression" className="space-y-3">
                                <Field label={t('rulesPage.condition')} htmlFor="rule-cond"
                                    action={<InfoTip label={t('calcPage.expression_help_title')} className="-my-1.5 self-center">{t('calcPage.expression_help')}</InfoTip>}>
                                    <ExpressionEditor id="rule-cond" value={draft.condition} onChange={(v) => set('condition', v)}
                                        test={testCond} onResult={setCondOk} rows={2} scope="rule-cond" placeholder="temperatura > 80" />
                                </Field>
                                <div className="sm:w-48">{duration('forText', 'rulesPage.for_label', forMs)}</div>
                            </TabsContent>
                        </Tabs>
                    </FormSection>

                    <FormSection title={t('rulesPage.section_clear')}>
                        <Field label={t('rulesPage.clear_condition')} optional htmlFor="rule-clear" hint={t('rulesPage.clear_help')}>
                            <ExpressionEditor id="rule-clear" value={draft.clear_condition} onChange={(v) => set('clear_condition', v)}
                                test={testCond} onResult={setClearOk} rows={1} scope="rule-clear" placeholder="temperatura < 75" />
                        </Field>
                        <div className="sm:w-48">{duration('clearForText', 'rulesPage.clear_for_label', clearForMs)}</div>
                    </FormSection>

                    <FormSection title={t('rulesPage.section_do')} action={(
                        <Button type="button" variant="outline" size="sm"
                            onClick={() => set('actions', [...draft.actions, { type: 'alarm', severity: draft.severity }])}>
                            <Plus size={16} aria-hidden /> {t('rulesPage.add_action')}
                        </Button>
                    )}>
                        <RuleActionsEditor actions={draft.actions} onChange={(a) => set('actions', a)} name={draft.name} severity={draft.severity} />
                        <div className="sm:w-48">{duration('throttleText', 'rulesPage.throttle_label', throttleMs)}</div>
                    </FormSection>

                    <label className="flex w-fit items-center gap-2 border-t-0 text-sm">
                        <Switch checked={draft.enabled} onCheckedChange={(v) => set('enabled', v)} /> {t('rulesPage.enabled')}
                    </label>
                </div>
                <DialogFooter>
                    {!valid && <p className="text-sm text-muted-foreground max-sm:order-last sm:mr-auto sm:self-center">{t('calcPage.missing', { what: missing.join(', ') })}</p>}
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={() => save.mutate()} disabled={!valid || save.isPending}>
                        {save.isPending ? t('calcPage.saving') : editing ? t('common.save') : t('common.create')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
