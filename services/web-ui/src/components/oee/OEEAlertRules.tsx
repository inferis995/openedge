import { useId, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEEAlertRule, type OEEAlertRuleRequest, type OEEProfile } from '@/api/dashboard';
import { Bell, Pencil, Plus, Trash2 } from '@/components/icons';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Card, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { PriorityLabel } from '@/components/ui/priority-mark';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { formatApiError, showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { formatNumber } from '@/lib/oee';
import { severityPriority } from '@/lib/status';
import { numberText, typedNumber } from '@/lib/typedNumber';
import { useAuthStore } from '@/stores/useAuthStore';

const METRICS = ['oee', 'availability', 'performance', 'quality'] as const;
const SEVERITIES = ['info', 'warning', 'critical'] as const;
/** The history is by the hour: a rule is about whole ones. */
const HOURS = [1, 2, 3, 4, 8, 12, 24];

const newRule: OEEAlertRuleRequest = { profile_id: null, name: '', metric: 'oee', op: '<', threshold: 70, sustained_minutes: 60, severity: 'warning', enabled: true };

const requestOf = ({ profile_id, name, metric, op, threshold, sustained_minutes, severity, enabled }: OEEAlertRule): OEEAlertRuleRequest =>
    ({ profile_id: profile_id ?? null, name, metric, op, threshold, sustained_minutes, severity, enabled });

const hoursOf = (minutes: number) => Math.max(1, Math.ceil(minutes / 60));

/** Who is told when the OEE of a line stays under what it should be, and for how long. */
export function OEEAlertRules({ profiles }: { profiles: OEEProfile[] }) {
    const { t } = useTranslation();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const [editing, setEditing] = useState<OEEAlertRule | null | undefined>(undefined);
    const rules = useQuery({ queryKey: ['oee-alert-rules'], queryFn: oeeApi.listAlertRules, refetchInterval: 60_000 });
    if (rules.isPending) return <PageSkeleton variant="table" rows={3} />;
    if (rules.isError && !rules.data) return <ErrorState title={t('oee.rules_error')} error={rules.error} onRetry={() => void rules.refetch()} />;
    const add = isAdmin && <Button onClick={() => setEditing(null)}><Plus size={16} /> {t('oee.new_rule')}</Button>;
    return (
        <Card>
            {rules.data.length === 0
                ? <EmptyState icon={Bell} title={t('oee.rules_empty')} description={t('oee.rules_empty_hint')} action={add} />
                : (
                    <>
                        <CardHeader className="flex-row flex-wrap items-center justify-between gap-3 space-y-0">
                            <div className="space-y-1">
                                <CardTitle>{t('oee.rules_title')}</CardTitle>
                                <CardDescription>{t('oee.rules_desc')}</CardDescription>
                            </div>
                            {add}
                        </CardHeader>
                        <Rules list={rules.data} profiles={profiles} edit={isAdmin ? setEditing : undefined} />
                    </>
                )}
            {editing !== undefined && <RuleEditor rule={editing} profiles={profiles} onClose={() => setEditing(undefined)} />}
        </Card>
    );
}

function Rules({ list, profiles, edit }: { list: OEEAlertRule[]; profiles: OEEProfile[]; edit?: (r: OEEAlertRule) => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const queries = useQueryClient();
    const change = async (doing: () => Promise<unknown>, failed: string) => {
        try {
            await doing();
        } catch (e) {
            showApiError(e, failed);
        }
        void queries.invalidateQueries({ queryKey: ['oee-alert-rules'] });
    };
    const remove = async (r: OEEAlertRule) => {
        if (!(await confirmAction({ title: t('ask.delete_named', { name: r.name }), destructive: true }))) return;
        await change(async () => {
            await oeeApi.deleteAlertRule(r.id);
            showApiSuccess(t('oee.rule_deleted'));
        }, t('oee.rule_delete_failed'));
    };
    return (
        <Table>
            <TableHeader>
                <TableRow>
                    <TableHead>{t('oee.rule')}</TableHead>
                    <TableHead>{t('oee.line')}</TableHead>
                    <TableHead>{t('oee.when')}</TableHead>
                    <TableHead>{t('oee.severity')}</TableHead>
                    <TableHead>{t('oeeProfiles.status')}</TableHead>
                    {edit && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}
                </TableRow>
            </TableHeader>
            <TableBody>
                {list.map((r) => {
                    const beyond = r.enabled && r.last_state === 'violating';
                    return (
                        <TableRow key={r.id}>
                            <TableCell>
                                <div>
                                    <p className="font-medium">{r.name}</p>
                                    {r.last_notified_at && (
                                        <p className="text-xs text-muted-foreground">
                                            {t('oee.last_notified', { when: new Date(r.last_notified_at).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'short' }) })}
                                        </p>
                                    )}
                                </div>
                            </TableCell>
                            <TableCell>{r.profile_id ? profiles.find((p) => p.id === r.profile_id)?.name ?? t('oee.line_n', { id: r.profile_id }) : t('oee.all_lines')}</TableCell>
                            <TableCell>
                                {t(r.op === '<' ? 'oee.rule_below' : 'oee.rule_above', {
                                    metric: t(`oee.metric_${r.metric}`), value: formatNumber(r.threshold, Number.isInteger(r.threshold) ? 0 : 1, lang), count: hoursOf(r.sustained_minutes),
                                })}
                            </TableCell>
                            <TableCell><PriorityLabel level={severityPriority(r.severity)} active={r.enabled}>{t(`oee.severity_${r.severity}`)}</PriorityLabel></TableCell>
                            <TableCell>
                                <StatusBadge tone={beyond ? 'warning' : r.enabled ? 'good' : 'neutral'}>{t(beyond ? 'oee.rule_beyond' : r.enabled ? 'oee.rule_on' : 'oee.rule_off')}</StatusBadge>
                            </TableCell>
                            {edit && (
                                <TableCell>
                                    <RowActions label={r.name} actions={[
                                        { id: 'edit', label: t('common.edit'), icon: Pencil, primary: true, onSelect: () => edit(r) },
                                        { id: 'toggle', label: t(r.enabled ? 'oee.disable' : 'oee.enable'), onSelect: () => void change(() => oeeApi.updateAlertRule(r.id, { ...requestOf(r), enabled: !r.enabled }), t('oee.rule_save_failed')) },
                                        { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => void remove(r) },
                                    ]} />
                                </TableCell>
                            )}
                        </TableRow>
                    );
                })}
            </TableBody>
        </Table>
    );
}

function RuleEditor({ rule, profiles, onClose }: { rule: OEEAlertRule | null; profiles: OEEProfile[]; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const queries = useQueryClient();
    const id = useId();
    const [r, setR] = useState<OEEAlertRuleRequest>(rule ? requestOf(rule) : newRule);
    const [threshold, setThreshold] = useState(numberText(r.threshold, i18n.language));
    const [tried, setTried] = useState(false);
    const set = <K extends keyof OEEAlertRuleRequest>(key: K, v: OEEAlertRuleRequest[K]) => setR((was) => ({ ...was, [key]: v }));
    const limit = typedNumber(threshold, i18n.language);
    const badLimit = limit === undefined || limit === null || limit < 0 || limit > 100;
    const noName = r.name.trim() === '';
    const save = useMutation({
        mutationFn: () => {
            const body = { ...r, name: r.name.trim(), threshold: limit ?? 0 };
            return rule ? oeeApi.updateAlertRule(rule.id, body) : oeeApi.createAlertRule(body);
        },
        onSuccess: () => {
            showApiSuccess(t(rule ? 'oee.rule_updated' : 'oee.rule_created'));
            void queries.invalidateQueries({ queryKey: ['oee-alert-rules'] });
            onClose();
        },
    });
    const hours = [...new Set([...HOURS, hoursOf(r.sustained_minutes)])].sort((a, b) => a - b);
    const submit = () => {
        setTried(true);
        if (!noName && !badLimit) save.mutate();
    };
    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="max-h-[92vh] overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t(rule ? 'oee.edit_rule_title' : 'oee.new_rule_title')}</DialogTitle>
                    <DialogDescription>{t('oee.rule_dialog_desc')}</DialogDescription>
                </DialogHeader>
                <form id={id} className="grid gap-4 py-2" onSubmit={(e) => { e.preventDefault(); submit(); }}>
                    <Field label={t('common.name')} htmlFor={`${id}-name`} error={tried && noName ? t('oeeProfiles.name_required') : undefined}>
                        <Input id={`${id}-name`} value={r.name} onChange={(e) => set('name', e.target.value)} placeholder={t('oee.rule_name_placeholder')} />
                    </Field>
                    <Field label={t('oee.line')} htmlFor={`${id}-line`}>
                        <NativeSelect id={`${id}-line`} className="w-full" value={r.profile_id ?? ''} onChange={(e) => set('profile_id', e.target.value ? Number(e.target.value) : null)}>
                            <option value="">{t('oee.all_lines')}</option>
                            {profiles.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                        </NativeSelect>
                    </Field>
                    <div className="grid gap-4 sm:grid-cols-3">
                        <Field label={t('oee.metric')} htmlFor={`${id}-metric`}>
                            <NativeSelect id={`${id}-metric`} className="w-full" value={r.metric} onChange={(e) => set('metric', e.target.value as OEEAlertRuleRequest['metric'])}>
                                {METRICS.map((m) => <option key={m} value={m}>{t(`oee.metric_${m}`)}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('oee.condition')} htmlFor={`${id}-op`}>
                            <NativeSelect id={`${id}-op`} className="w-full" value={r.op} onChange={(e) => set('op', e.target.value as '<' | '>')}>
                                <option value="<">{t('oee.below')}</option>
                                <option value=">">{t('oee.above')}</option>
                            </NativeSelect>
                        </Field>
                        <Field label={t('oee.threshold_pct')} htmlFor={`${id}-limit`} error={badLimit ? t('oee.threshold_invalid') : undefined}>
                            <Input id={`${id}-limit`} inputMode="decimal" value={threshold} onChange={(e) => setThreshold(e.target.value)} />
                        </Field>
                    </div>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('oee.for_how_long')} htmlFor={`${id}-hours`} hint={t('oee.for_how_long_hint')}>
                            <NativeSelect id={`${id}-hours`} className="w-full" value={hoursOf(r.sustained_minutes)} onChange={(e) => set('sustained_minutes', 60 * Number(e.target.value))}>
                                {hours.map((h) => <option key={h} value={h}>{t('oee.hours_in_a_row', { count: h })}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('oee.severity')} htmlFor={`${id}-sev`} hint={t('oee.severity_hint')}>
                            <NativeSelect id={`${id}-sev`} className="w-full" value={r.severity} onChange={(e) => set('severity', e.target.value as OEEAlertRuleRequest['severity'])}>
                                {SEVERITIES.map((s) => <option key={s} value={s}>{t(`oee.severity_${s}`)}</option>)}
                            </NativeSelect>
                        </Field>
                    </div>
                    <div className="flex items-center gap-3">
                        <Switch id={`${id}-on`} checked={r.enabled} onCheckedChange={(v) => set('enabled', v)} />
                        <Label htmlFor={`${id}-on`}>{t('oee.rule_active')}</Label>
                    </div>
                    <FormError>{save.error ? formatApiError(save.error).message : undefined}</FormError>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={save.isPending}>{t('common.cancel')}</Button>
                    <Button type="submit" form={id} disabled={save.isPending}>{t(rule ? 'oeeProfiles.save_changes' : 'oee.create_rule')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
