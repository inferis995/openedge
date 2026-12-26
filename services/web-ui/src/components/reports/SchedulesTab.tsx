import { useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { CalendarClock, Plus } from '@/components/icons';

import { cronPresets, parseEmails, reportsApi, type ReportSchedule, type ReportTemplate, type ScheduleInput } from '@/api/reports';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useNavigationStore } from '@/stores/useNavigationStore';
import PeriodFields from './PeriodFields';
import { dateTime, describeCron, FORMAT_LABEL, knownZone, outcomeOf, periodProblem, readableCron, useCanManageReports, wrongEmail } from './shared';

type Draft = ScheduleInput & { id?: number; emailsText: string };

const CUSTOM = 'custom';

function ScheduleDialog({ initial, templates, saving, onSave, onClose }: {
    initial: Draft;
    templates: ReportTemplate[];
    saving: boolean;
    onSave: (d: Draft) => void;
    onClose: () => void;
}) {
    const { t, i18n } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data: meta } = useQuery({ queryKey: ['reports-meta'], queryFn: reportsApi.meta, staleTime: 3600_000 });
    const { data: users = [] } = useQuery({ queryKey: ['report-recipients', orgId], queryFn: reportsApi.recipients });
    const { data: settings } = useQuery({ queryKey: ['report-settings', orgId], queryFn: reportsApi.settings });
    const [d, setD] = useState(initial);
    const [own, setOwn] = useState(!cronPresets.some((p) => p.cron === initial.cron));
    const [tried, setTried] = useState(false);
    const form = useRef<HTMLDivElement>(null);
    const set = (p: Partial<Draft>) => setD({ ...d, ...p });
    const notAnEmail = wrongEmail(d.emailsText);
    const problems = {
        name: d.name.trim() === '',
        zone: !knownZone(d.timezone),
        cron: own && !readableCron(d.cron),
        period: !!periodProblem(d.period),
        files: d.formats.length === 0,
        emails: !!notAnEmail,
    };
    const wrong = (what: keyof typeof problems) => tried && problems[what];
    const submit = () => {
        if (!Object.values(problems).some(Boolean)) {
            onSave(d);
            return;
        }
        flushSync(() => setTried(true));
        form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
    };
    const ids = d.recipients.user_ids;
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader><DialogTitle>{t(d.id ? 'scheduledReports.edit_schedule' : 'scheduledReports.new_schedule')}</DialogTitle></DialogHeader>
                <div ref={form} className="space-y-6">
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('scheduledReports.schedule.name')} htmlFor="sch-name" error={wrong('name') ? t('scheduledReports.name_needed') : undefined}>
                            <Input id="sch-name" value={d.name} maxLength={200} aria-invalid={wrong('name')} onChange={(e) => set({ name: e.target.value })} />
                        </Field>
                        <Field label={t('scheduledReports.schedule.template')} htmlFor="sch-template">
                            <NativeSelect id="sch-template" className="w-full" value={d.template_id} onChange={(e) => set({ template_id: Number(e.target.value) })}>
                                {templates.map((tpl) => <option key={tpl.id} value={tpl.id}>{tpl.name}</option>)}
                            </NativeSelect>
                        </Field>
                    </div>

                    <section className="space-y-3 border-t pt-4">
                        <h3 className="text-sm font-semibold">{t('scheduledReports.schedule.when')}</h3>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field label={t('scheduledReports.schedule.repeat')} htmlFor="sch-when">
                                <NativeSelect id="sch-when" className="w-full" value={own ? CUSTOM : d.cron}
                                    onChange={(e) => { const v = e.target.value; setOwn(v === CUSTOM); if (v !== CUSTOM) set({ cron: v }); }}>
                                    {cronPresets.map((p) => <option key={p.key} value={p.cron}>{t(`scheduledReports.cron.${p.key}`)}</option>)}
                                    <option value={CUSTOM}>{t('scheduledReports.cron.custom')}</option>
                                </NativeSelect>
                            </Field>
                            <Field label={t('scheduledReports.schedule.timezone')} htmlFor="sch-zone" hint={t('scheduledReports.schedule.timezone_hint')}
                                error={wrong('zone') ? t('scheduledReports.problem.zone') : undefined}>
                                <Input id="sch-zone" value={d.timezone} aria-invalid={wrong('zone')} placeholder={settings?.timezone || meta?.server_timezone} onChange={(e) => set({ timezone: e.target.value })} />
                            </Field>
                            {own && (
                                <Field label={t('scheduledReports.schedule.cron')} htmlFor="sch-cron" className="sm:col-span-2" hint={describeCron(d.cron, t, i18n.language) ?? t('scheduledReports.schedule.cron_hint')}
                                    error={wrong('cron') ? t('scheduledReports.problem.cron') : undefined}>
                                    <Input id="sch-cron" className="font-mono sm:w-60" value={d.cron} aria-invalid={wrong('cron')} onChange={(e) => set({ cron: e.target.value })} />
                                </Field>
                            )}
                        </div>
                        <PeriodFields value={d.period} checked={tried} onChange={(period) => set({ period })} />
                    </section>

                    <section className="space-y-3 border-t pt-4">
                        <h3 className="text-sm font-semibold">{t('scheduledReports.schedule.delivery')}</h3>
                        <div className="flex flex-wrap gap-x-6 gap-y-2" role="group" aria-label={t('scheduledReports.archive.files')}>
                            {(['pdf', 'xlsx'] as const).map((f) => (
                                <label key={f} className="flex items-center gap-2 text-sm">
                                    <Checkbox checked={d.formats.includes(f)} aria-invalid={wrong('files')}
                                        onCheckedChange={() => set({ formats: d.formats.includes(f) ? d.formats.filter((x) => x !== f) : [...d.formats, f] })} />
                                    {FORMAT_LABEL[f]}
                                </label>
                            ))}
                            {wrong('files') && <p role="alert" className="w-full text-xs font-medium text-status-critical">{t('scheduledReports.problem.files')}</p>}
                        </div>
                        {users.length > 0 && (
                            <div className="space-y-1.5">
                                <p className="text-sm font-medium">{t('scheduledReports.schedule.users')}</p>
                                <div className="max-h-44 divide-y overflow-auto rounded-md border">
                                    {users.map((u) => (
                                        <label key={u.id} className="flex cursor-pointer items-center gap-3 px-3 py-2 text-sm hover:bg-muted/60 max-sm:min-h-11">
                                            <Checkbox checked={ids.includes(u.id)}
                                                onCheckedChange={() => set({ recipients: { ...d.recipients, user_ids: ids.includes(u.id) ? ids.filter((x) => x !== u.id) : [...ids, u.id] } })} />
                                            <span className="min-w-0 flex-1 truncate">{u.full_name || u.username}</span>
                                            <span className="min-w-0 max-w-[50%] truncate text-xs text-muted-foreground">{u.email || t('scheduledReports.schedule.no_email')}</span>
                                        </label>
                                    ))}
                                </div>
                            </div>
                        )}
                        <Field label={t('scheduledReports.schedule.emails')} htmlFor="sch-emails" hint={t('scheduledReports.schedule.emails_hint')}
                            error={wrong('emails') ? t('scheduledReports.problem.email', { address: notAnEmail }) : undefined}>
                            <Textarea id="sch-emails" rows={2} value={d.emailsText} aria-invalid={wrong('emails')} onChange={(e) => set({ emailsText: e.target.value })} />
                        </Field>
                    </section>

                    <label className="flex items-center gap-3 border-t pt-4 text-sm font-medium">
                        <Switch checked={d.enabled} onCheckedChange={(enabled) => set({ enabled })} />
                        {t('scheduledReports.enabled_long')}
                    </label>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={saving} onClick={submit}>{t('scheduledReports.save_schedule')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** The reports that run by themselves: what, when, to whom, and how the last one went. */
export default function SchedulesTab({ onTemplates }: { onTemplates: () => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const canManage = useCanManageReports();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data: templates = [] } = useQuery({ queryKey: ['report-templates', orgId], queryFn: reportsApi.templates });
    const { data: schedules = [], isLoading, error, refetch } = useQuery({
        queryKey: ['report-schedules', orgId], queryFn: reportsApi.schedules, refetchInterval: 15000,
    });
    const [draft, setDraft] = useState<Draft | null>(null);
    const refresh = (key: string) => void qc.invalidateQueries({ queryKey: [key] });
    const save = useMutation({
        mutationFn: (s: Draft) => reportsApi.saveSchedule({ ...s, recipients: { user_ids: s.recipients.user_ids, emails: parseEmails(s.emailsText) } }),
        onSuccess: () => { setDraft(null); refresh('report-schedules'); toast.success(t('scheduledReports.schedule_saved')); },
        onError: (e) => showApiError(e),
    });
    const remove = useMutation({ mutationFn: reportsApi.deleteSchedule, onSuccess: () => refresh('report-schedules'), onError: (e) => showApiError(e) });
    const run = useMutation({
        mutationFn: reportsApi.runSchedule,
        onSuccess: () => { toast.success(t('scheduledReports.queued')); setTimeout(() => { refresh('report-archive'); refresh('report-schedules'); }, 3000); },
        onError: (e) => showApiError(e),
    });
    const toggle = useMutation({
        mutationFn: (s: ReportSchedule) => reportsApi.saveSchedule({ ...s, enabled: !s.enabled }),
        onSuccess: () => refresh('report-schedules'),
        onError: (e) => showApiError(e),
    });

    const create = () => setDraft({
        template_id: templates[0]?.id ?? 0, name: '', cron: '0 6 * * *', timezone: '', period: { kind: 'day', offset: -1 },
        formats: ['pdf', 'xlsx'], recipients: { user_ids: [], emails: [] }, enabled: true, emailsText: '',
    });
    const newButton = <Button onClick={create}><Plus size={16} aria-hidden /> {t('scheduledReports.new_schedule')}</Button>;
    const covers = (s: ReportSchedule) => (s.period.kind === 'custom'
        ? t('scheduledReports.period.custom')
        : t(`scheduledReports.covers.${s.period.kind}_${s.period.offset === 0 ? 'current' : 'previous'}`));

    return (
        <QueryState isLoading={isLoading} error={schedules.length === 0 ? error : undefined} onRetry={() => void refetch()}>
            {schedules.length === 0 ? (
                <EmptyState icon={CalendarClock} title={t('scheduledReports.no_schedules')} className="rounded-lg border bg-card"
                    description={t(templates.length === 0 ? 'scheduledReports.no_schedules_first_template' : 'scheduledReports.no_schedules_desc')}
                    action={!canManage ? undefined : templates.length > 0 ? newButton
                        : <Button variant="outline" onClick={onTemplates}>{t('scheduledReports.go_templates')}</Button>} />
            ) : (
                <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                        <p className="max-w-[72ch] text-sm text-muted-foreground">{t('scheduledReports.schedules_intro')}</p>
                        {canManage && newButton}
                    </div>
                    <Card className="overflow-hidden">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('scheduledReports.archive.title')}</TableHead>
                                    <TableHead>{t('scheduledReports.schedule.when')}</TableHead>
                                    <TableHead>{t('scheduledReports.schedule.covers')}</TableHead>
                                    <TableHead>{t('scheduledReports.schedule.sent_to')}</TableHead>
                                    <TableHead>{t('scheduledReports.next_run')}</TableHead>
                                    <TableHead>{t('scheduledReports.last_status')}</TableHead>
                                    <TableHead>{t('scheduledReports.enabled')}</TableHead>
                                    <TableHead className="w-12" />
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {schedules.map((s) => {
                                    const words = describeCron(s.cron, t, lang);
                                    const last = s.last_status ? outcomeOf(s.last_status) : null;
                                    const people = s.recipients.user_ids.length + s.recipients.emails.length;
                                    return (
                                        <TableRow key={s.id}>
                                            <TableCell>
                                                <div className="">
                                                    <p className="font-medium">{s.name}</p>
                                                    <p className="text-xs text-muted-foreground">{s.template_name}</p>
                                                </div>
                                            </TableCell>
                                            <TableCell>
                                                <div className="max-sm:text-right">
                                                    <p>{words ?? <span className="font-mono text-xs">{s.cron}</span>}</p>
                                                    {s.timezone && <p className="text-xs text-muted-foreground">{s.timezone}</p>}
                                                </div>
                                            </TableCell>
                                            <TableCell>{covers(s)}</TableCell>
                                            <TableCell>
                                                <div className="max-sm:text-right">
                                                    <p>{people > 0 ? t('scheduledReports.n_recipients', { count: people }) : t('scheduledReports.only_archive')}</p>
                                                    <p className="text-xs text-muted-foreground">{s.formats.map((f) => FORMAT_LABEL[f]).join(', ')}</p>
                                                </div>
                                            </TableCell>
                                            <TableCell className={s.enabled ? undefined : 'text-muted-foreground'}>
                                                {!s.enabled ? t('scheduledReports.paused') : s.next_run_at ? dateTime(s.next_run_at, lang) : '–'}
                                            </TableCell>
                                            <TableCell>
                                                {last
                                                    ? <span title={last.detail || undefined}><StatusBadge tone={last.tone}>{t(`scheduledReports.outcome.${last.key}`, { defaultValue: last.key })}</StatusBadge></span>
                                                    : <span className="text-muted-foreground">–</span>}
                                            </TableCell>
                                            <TableCell>
                                                <Switch checked={s.enabled} disabled={!canManage} onCheckedChange={() => toggle.mutate(s)}
                                                    aria-label={`${t('scheduledReports.enabled')}: ${s.name}`} />
                                            </TableCell>
                                            <TableCell className="py-1">
                                                {canManage && (
                                                    <RowActions label={s.name} actions={[
                                                        { id: 'run', label: t('scheduledReports.run_now'), onSelect: () => run.mutate(s.id) },
                                                        { id: 'edit', label: t('common.edit'), onSelect: () => setDraft({ ...s, emailsText: s.recipients.emails.join(', ') }) },
                                                        {
                                                            id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true,
                                                            onSelect: () => void confirmAction({ title: t('scheduledReports.delete_schedule', { name: s.name }), destructive: true })
                                                                .then((ok) => ok && remove.mutate(s.id)),
                                                        },
                                                    ]} />
                                                )}
                                            </TableCell>
                                        </TableRow>
                                    );
                                })}
                            </TableBody>
                        </Table>
                    </Card>
                </div>
            )}
            {draft && (
                <ScheduleDialog key={draft.id ?? 'new'} initial={draft} templates={templates} saving={save.isPending}
                    onSave={(d) => save.mutate(d)} onClose={() => setDraft(null)} />
            )}
        </QueryState>
    );
}
