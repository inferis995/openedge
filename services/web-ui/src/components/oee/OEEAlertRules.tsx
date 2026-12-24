import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { Bell, Loader2, Pencil, Plus, Power, PowerOff, Trash2 } from '@/components/icons';

import { oeeApi, OEEAlertRule, OEEAlertRuleRequest, OEEProfile } from '@/api/dashboard';
import { SeverityBadge } from '@/components/alarms/SeverityBadge';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import {
    Dialog, DialogContent, DialogHeader, DialogTitle, DialogFooter, DialogDescription,
} from '@/components/ui/dialog';
import {
    Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select';
import { confirmAction } from '@/lib/confirm';
import { severityTone } from '@/lib/status';
import i18n from '@/i18n';
import { num } from './shared';

// "OEE of line A under 70% for 60 minutes: tell someone". The server checks
// the rules every five minutes against the saved history.

// i18n keys, resolved with t() at render.
const METRIC_LABELS: Record<string, string> = {
    oee:          'oee.metric_oee',
    availability: 'oee.availability',
    performance:  'oee.performance',
    quality:      'oee.quality',
};

interface Props {
    profiles: OEEProfile[];
}

export const OEEAlertRules = ({ profiles }: Props) => {
    const { t } = useTranslation();
    const [editorOpen, setEditorOpen] = useState(false);
    const [editing, setEditing] = useState<OEEAlertRule | null>(null);
    const queryClient = useQueryClient();

    const { data: rules, isLoading, error, refetch } = useQuery({
        queryKey: ['oee-alert-rules'],
        queryFn: oeeApi.listAlertRules,
    });

    const handleDelete = async (r: OEEAlertRule) => {
        if (!(await confirmAction({ title: i18n.t('ask.delete_named', { name: r.name }), destructive: true }))) return;
        try {
            await oeeApi.deleteAlertRule(r.id);
            toast.success(t('oee.rule_deleted'));
            queryClient.invalidateQueries({ queryKey: ['oee-alert-rules'] });
        } catch (e: unknown) {
            toast.error(t('oee.error_with_msg', { msg: (e as Error)?.message ?? t('oee.unknown_error') }));
        }
    };

    const handleToggle = async (r: OEEAlertRule) => {
        try {
            await oeeApi.updateAlertRule(r.id, ruleToRequest(r, { enabled: !r.enabled }));
            queryClient.invalidateQueries({ queryKey: ['oee-alert-rules'] });
        } catch (e: unknown) {
            toast.error(t('oee.error_with_msg', { msg: (e as Error)?.message ?? t('oee.unknown_error') }));
        }
    };

    const openNew = () => { setEditing(null); setEditorOpen(true); };

    return (
        <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
                <p className="max-w-[72ch] text-sm text-muted-foreground">{t('oee.rules_intro')}</p>
                {(rules?.length ?? 0) > 0 && (
                    <Button variant="outline" onClick={openNew}><Plus size={16} /> {t('oee.new_rule')}</Button>
                )}
            </div>

            {isLoading ? (
                <PageSkeleton variant="table" rows={3} />
            ) : error && !rules ? (
                <ErrorState error={error} onRetry={() => void refetch()} />
            ) : (rules?.length ?? 0) === 0 ? (
                <Card>
                    <EmptyState icon={Bell} title={t('oee.rules_empty')} description={t('oee.rules_empty_hint')}
                        action={<Button variant="outline" onClick={openNew}><Plus size={16} /> {t('oee.new_rule')}</Button>} />
                </Card>
            ) : (
                <Card className="overflow-hidden">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('common.name')}</TableHead>
                                <TableHead>{t('oee.profile')}</TableHead>
                                <TableHead>{t('oee.condition')}</TableHead>
                                <TableHead>{t('oee.severity')}</TableHead>
                                <TableHead>{t('oee.state')}</TableHead>
                                <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {(rules ?? []).map((r) => (
                                <RuleRow
                                    key={r.id}
                                    r={r}
                                    profiles={profiles}
                                    onEdit={() => { setEditing(r); setEditorOpen(true); }}
                                    onDelete={() => handleDelete(r)}
                                    onToggle={() => handleToggle(r)}
                                />
                            ))}
                        </TableBody>
                    </Table>
                </Card>
            )}

            <AlertRuleEditor
                open={editorOpen}
                onClose={() => setEditorOpen(false)}
                initial={editing}
                profiles={profiles}
                onSaved={() => queryClient.invalidateQueries({ queryKey: ['oee-alert-rules'] })}
            />
        </div>
    );
};

const RuleRow = ({
    r, profiles, onEdit, onDelete, onToggle,
}: { r: OEEAlertRule; profiles: OEEProfile[]; onEdit: () => void; onDelete: () => void; onToggle: () => void }) => {
    const { t, i18n: i18nInst } = useTranslation();
    const profileLabel = r.profile_id
        ? profiles.find((p) => p.id === r.profile_id)?.name ?? t('oee.profile_n', { id: r.profile_id })
        : t('oee.overall_rollup');
    const violating = r.last_state === 'violating' && r.enabled;
    return (
        <TableRow>
            <TableCell className="font-medium">{r.name}</TableCell>
            <TableCell>{profileLabel}</TableCell>
            <TableCell>
                {t(r.op === '<' ? 'oee.rule_below' : 'oee.rule_above', {
                    metric: METRIC_LABELS[r.metric] ? t(METRIC_LABELS[r.metric]) : r.metric,
                    threshold: num(r.threshold, i18nInst.language, Number.isInteger(r.threshold) ? 0 : 1), minutes: r.sustained_minutes,
                })}
            </TableCell>
            <TableCell><SeverityBadge severity={r.severity} active={violating} /></TableCell>
            <TableCell>
                <div className="flex flex-col items-start gap-0.5 max-sm:items-end">
                    {!r.enabled ? <StatusBadge tone="neutral">{t('oee.disabled')}</StatusBadge>
                        : violating ? <StatusBadge tone={severityTone(r.severity)}>{t('oee.violating')}</StatusBadge>
                            : <StatusBadge tone="good">{t('oee.within')}</StatusBadge>}
                    {r.last_notified_at && (
                        <span className="text-xs text-muted-foreground">
                            {t('oee.last_notified', { when: new Date(r.last_notified_at).toLocaleString(i18nInst.language, { dateStyle: 'short', timeStyle: 'short' }) })}
                        </span>
                    )}
                </div>
            </TableCell>
            <TableCell>
                <RowActions label={r.name} actions={[
                    { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: onEdit },
                    { id: 'toggle', label: r.enabled ? t('oee.disable') : t('oee.enable'), icon: r.enabled ? PowerOff : Power, onSelect: onToggle },
                    { id: 'delete', label: t('common.delete'), icon: Trash2, onSelect: onDelete, destructive: true, separatorBefore: true },
                ]} />
            </TableCell>
        </TableRow>
    );
};

const ruleToRequest = (r: OEEAlertRule, overrides?: Partial<OEEAlertRuleRequest>): OEEAlertRuleRequest => ({
    profile_id: r.profile_id ?? null,
    name: r.name,
    metric: r.metric,
    op: r.op,
    threshold: r.threshold,
    sustained_minutes: r.sustained_minutes,
    severity: r.severity,
    enabled: r.enabled,
    ...overrides,
});

const AlertRuleEditor = ({
    open, onClose, initial, profiles, onSaved,
}: {
    open: boolean;
    onClose: () => void;
    initial: OEEAlertRule | null;
    profiles: OEEProfile[];
    onSaved: () => void;
}) => {
    const { t } = useTranslation();
    const [name, setName]       = useState('');
    const [profileId, setProfileId] = useState<number | null>(null);
    const [metric, setMetric]   = useState<'oee' | 'availability' | 'performance' | 'quality'>('oee');
    const [op, setOp]           = useState<'<' | '>'>('<');
    const [threshold, setThreshold] = useState(70);
    const [sustained, setSustained] = useState(60);
    const [severity, setSeverity] = useState<'info' | 'warning' | 'critical'>('warning');
    const [enabled, setEnabled] = useState(true);
    const [saving, setSaving]   = useState(false);

    // Re-seed the form whenever the dialog opens or the edited rule changes.
    // Adjusted during render (not in an effect) so the form never paints stale values.
    const [seededFor, setSeededFor] = useState<{ open: boolean; initial: OEEAlertRule | null } | null>(null);
    if (seededFor === null || seededFor.open !== open || seededFor.initial !== initial) {
        setSeededFor({ open, initial });
        if (open && initial) {
            setName(initial.name);
            setProfileId(initial.profile_id ?? null);
            setMetric(initial.metric);
            setOp(initial.op);
            setThreshold(initial.threshold);
            setSustained(initial.sustained_minutes);
            setSeverity(initial.severity);
            setEnabled(initial.enabled);
        } else if (open) {
            setName(''); setProfileId(null); setMetric('oee'); setOp('<');
            setThreshold(70); setSustained(60); setSeverity('warning'); setEnabled(true);
        }
    }

    const handleSave = async () => {
        if (!name.trim()) {
            toast.error(t('oee.name_required'));
            return;
        }
        setSaving(true);
        try {
            const payload: OEEAlertRuleRequest = {
                profile_id: profileId,
                name: name.trim(),
                metric, op, threshold,
                sustained_minutes: Math.max(60, sustained),
                severity, enabled,
            };
            if (initial) {
                await oeeApi.updateAlertRule(initial.id, payload);
                toast.success(t('oee.rule_updated'));
            } else {
                await oeeApi.createAlertRule(payload);
                toast.success(t('oee.rule_created'));
            }
            onSaved();
            onClose();
        } catch (e: unknown) {
            toast.error(t('oee.error_with_msg', { msg: (e as Error)?.message ?? t('oee.unknown_error') }));
        } finally {
            setSaving(false);
        }
    };

    return (
        <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{initial ? t('oee.edit_rule_title') : t('oee.new_rule_title')}</DialogTitle>
                    <DialogDescription>{t('oee.rule_dialog_desc')}</DialogDescription>
                </DialogHeader>

                <div className="grid gap-4 sm:grid-cols-6">
                    <Field label={t('common.name')} htmlFor="rule-name" className="sm:col-span-6">
                        <Input id="rule-name" value={name} onChange={(e) => setName(e.target.value)} placeholder={t('oee.rule_name_placeholder')} />
                    </Field>
                    <Field label={t('oee.profile')} htmlFor="rule-profile" className="sm:col-span-6">
                        <Select
                            value={profileId === null ? 'rollup' : String(profileId)}
                            onValueChange={(v) => setProfileId(v === 'rollup' ? null : parseInt(v, 10))}
                        >
                            <SelectTrigger id="rule-profile"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="rollup">{t('oee.overall_rollup_all')}</SelectItem>
                                {profiles.map((p) => (
                                    <SelectItem key={p.id} value={String(p.id)}>{p.name}</SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    </Field>
                    <Field label={t('oee.metric')} htmlFor="rule-metric" className="sm:col-span-2">
                        <Select value={metric} onValueChange={(v) => setMetric(v as typeof metric)}>
                            <SelectTrigger id="rule-metric"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="oee">OEE</SelectItem>
                                <SelectItem value="availability">{t('oee.availability')}</SelectItem>
                                <SelectItem value="performance">{t('oee.performance')}</SelectItem>
                                <SelectItem value="quality">{t('oee.quality')}</SelectItem>
                            </SelectContent>
                        </Select>
                    </Field>
                    <Field label={t('oee.condition')} htmlFor="rule-op" className="sm:col-span-2">
                        <Select value={op} onValueChange={(v) => setOp(v as '<' | '>')}>
                            <SelectTrigger id="rule-op"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="<">{t('oee.below')}</SelectItem>
                                <SelectItem value=">">{t('oee.above')}</SelectItem>
                            </SelectContent>
                        </Select>
                    </Field>
                    <Field label={t('oee.threshold_pct')} htmlFor="rule-threshold" className="sm:col-span-2">
                        <Input
                            id="rule-threshold" type="number" min={0} max={100} step={1}
                            value={threshold}
                            onChange={(e) => setThreshold(parseFloat(e.target.value) || 0)}
                        />
                    </Field>
                    <Field label={t('oee.min_duration')} htmlFor="rule-sustained" hint={t('oee.min_duration_hint')} className="sm:col-span-3">
                        <Input
                            id="rule-sustained" type="number" min={60} step={60}
                            value={sustained}
                            onChange={(e) => setSustained(parseInt(e.target.value) || 60)}
                        />
                    </Field>
                    <Field label={t('oee.severity')} htmlFor="rule-severity" className="sm:col-span-3">
                        <Select value={severity} onValueChange={(v) => setSeverity(v as typeof severity)}>
                            <SelectTrigger id="rule-severity"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="info">{t('oee.severity_info_desc')}</SelectItem>
                                <SelectItem value="warning">{t('oee.severity_warning_desc')}</SelectItem>
                                <SelectItem value="critical">{t('oee.severity_critical_desc')}</SelectItem>
                            </SelectContent>
                        </Select>
                    </Field>
                    <div className="flex items-center gap-2.5 sm:col-span-6">
                        <Switch id="rule-enabled" checked={enabled} onCheckedChange={setEnabled} />
                        <Label htmlFor="rule-enabled" className="cursor-pointer">{t('oee.active')}</Label>
                    </div>
                </div>

                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={saving}>{t('common.cancel')}</Button>
                    <Button onClick={handleSave} disabled={saving}>
                        {saving && <Loader2 size={16} className="animate-spin" />}
                        {t('common.save')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
};
