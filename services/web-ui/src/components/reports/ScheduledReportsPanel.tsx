import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CalendarClock, Copy, Download, FileText, Link2, Pencil, Play, Plus, Trash2 } from 'lucide-react';
import { toast } from 'sonner';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Textarea } from '@/components/ui/textarea';
import BandCalendarEditor from '@/components/reports/BandCalendarEditor';
import { parseCalendar } from '@/lib/bandCalendar';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import {
    type ArchiveEntry, type Calendar, type Definition, type PeriodSpec, type ReportFormat, type ReportSchedule, type ReportSettings,
    type ReportTemplate, type ScheduleInput, cronPresets, parseEmails, reportsApi, saveBlob,
} from '@/api/reports';
import { sitesApi } from '@/api/sites';
import { tagsApi } from '@/api/tags';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import TemplateEditor, { type TemplateDraft } from './TemplateEditor';
import { selectClass } from './shared';

const blankDefinition = (): Definition => ({ title: '', language: 'it', orientation: 'portrait', header: { show_organization: true, show_logo: true }, sections: [] });

const humanSize = (n: number) => (n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} KB`);

function PeriodFields({ value, onChange }: { value: PeriodSpec; onChange: (p: PeriodSpec) => void }) {
    const { t } = useTranslation();
    return (
        <div className="grid grid-cols-2 gap-2">
            <select className={selectClass} value={value.kind} onChange={(e) => onChange({ ...value, kind: e.target.value as PeriodSpec['kind'] })}>
                {(['day', 'week', 'month', 'custom'] as const).map((k) => <option key={k} value={k}>{t(`scheduledReports.period.${k}`)}</option>)}
            </select>
            {value.kind === 'custom' ? (
                <div className="col-span-2 grid grid-cols-2 gap-2">
                    <Input type="date" value={value.from ?? ''} onChange={(e) => onChange({ ...value, from: e.target.value })} />
                    <Input type="date" value={value.to ?? ''} onChange={(e) => onChange({ ...value, to: e.target.value })} />
                </div>
            ) : (
                <select className={selectClass} value={value.offset} onChange={(e) => onChange({ ...value, offset: Number(e.target.value) })}>
                    <option value={-1}>{t('scheduledReports.period.previous')}</option>
                    <option value={0}>{t('scheduledReports.period.current')}</option>
                </select>
            )}
        </div>
    );
}

/**
 * Scheduled reports: templates (sections, tags, aggregates, charts), the
 * schedules that run them and send them, the archive of what was generated,
 * and the organization's settings (time zone, retention, band calendars).
 */
export default function ScheduledReportsPanel() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin, user } = useAuthStore();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const canManage = isAdmin() || user?.permissions?.can_manage_reports === true;

    const { data: meta } = useQuery({ queryKey: ['reports-meta'], queryFn: reportsApi.meta, staleTime: 3600_000 });
    const { data: templates = [], isLoading: templatesLoading, error: templatesError, refetch: refetchTemplates } = useQuery({ queryKey: ['report-templates', orgId], queryFn: reportsApi.templates });
    const { data: schedules = [] } = useQuery({ queryKey: ['report-schedules', orgId], queryFn: reportsApi.schedules, refetchInterval: 15000 });
    const { data: archive = [] } = useQuery({ queryKey: ['report-archive', orgId], queryFn: reportsApi.archive, refetchInterval: 15000 });
    const { data: cal } = useQuery({ queryKey: ['report-calendars', orgId], queryFn: reportsApi.calendars });
    const { data: tags = [] } = useQuery({ queryKey: ['tags-with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
    const { data: sites = [] } = useQuery({ queryKey: ['sites-of-org', orgId], queryFn: () => (orgId ? sitesApi.getByOrg(orgId) : Promise.resolve([])) });
    const { data: users = [] } = useQuery({ queryKey: ['report-recipients', orgId], queryFn: reportsApi.recipients, enabled: canManage });
    const { data: settings } = useQuery({ queryKey: ['report-settings', orgId], queryFn: reportsApi.settings });

    const presets = meta?.preset_calendars ?? cal?.presets ?? {};
    const calendars = cal?.calendars ?? [];
    const refresh = (key: string) => void qc.invalidateQueries({ queryKey: [key] });
    const fmtDate = (s: string | null | undefined) => (s ? new Date(s).toLocaleString(i18n.language) : '—');

    // ---- templates ----
    const [draft, setDraft] = useState<TemplateDraft | null>(null);
    const saveTemplate = useMutation({
        mutationFn: (d: TemplateDraft) => reportsApi.saveTemplate(d),
        onSuccess: () => { setDraft(null); refresh('report-templates'); toast.success(t('scheduledReports.saved')); },
        onError: (e) => showApiError(e),
    });
    const removeTemplate = useMutation({
        mutationFn: reportsApi.deleteTemplate,
        onSuccess: () => { refresh('report-templates'); refresh('report-schedules'); },
        onError: (e) => showApiError(e),
    });
    const [busy, setBusy] = useState<string | null>(null);
    const previewTemplate = async (tpl: ReportTemplate, format: ReportFormat) => {
        setBusy(`${tpl.id}-${format}`);
        try {
            const { blob, name } = await reportsApi.previewTemplate(tpl.id, { kind: 'day', offset: -1 }, format);
            saveBlob(blob, name);
        } catch (e) {
            showApiError(e, t('scheduledReports.preview_failed'));
        } finally {
            setBusy(null);
        }
    };
    const [runFor, setRunFor] = useState<{ tpl: ReportTemplate; period: PeriodSpec; emails: string } | null>(null);
    const runTemplate = useMutation({
        mutationFn: (r: { tpl: ReportTemplate; period: PeriodSpec; emails: string }) =>
            reportsApi.runTemplate(r.tpl.id, r.period, { user_ids: [], emails: parseEmails(r.emails) }, ['pdf', 'xlsx']),
        onSuccess: () => { setRunFor(null); toast.success(t('scheduledReports.queued')); setTimeout(() => refresh('report-archive'), 3000); },
        onError: (e) => showApiError(e),
    });

    // ---- schedules ----
    const [sched, setSched] = useState<(ScheduleInput & { id?: number; emailsText: string }) | null>(null);
    const newSchedule = (): ScheduleInput & { emailsText: string } => ({
        template_id: templates[0]?.id ?? 0, name: '', cron: '0 6 * * *', timezone: '', period: { kind: 'day', offset: -1 },
        formats: ['pdf', 'xlsx'], recipients: { user_ids: [], emails: [] }, enabled: true, emailsText: '',
    });
    const saveSchedule = useMutation({
        mutationFn: (s: ScheduleInput & { id?: number; emailsText: string }) =>
            reportsApi.saveSchedule({ ...s, recipients: { user_ids: s.recipients.user_ids, emails: parseEmails(s.emailsText) } }),
        onSuccess: () => { setSched(null); refresh('report-schedules'); toast.success(t('scheduledReports.saved')); },
        onError: (e) => showApiError(e),
    });
    const removeSchedule = useMutation({ mutationFn: reportsApi.deleteSchedule, onSuccess: () => refresh('report-schedules'), onError: (e) => showApiError(e) });
    const runSchedule = useMutation({
        mutationFn: reportsApi.runSchedule,
        onSuccess: () => { toast.success(t('scheduledReports.queued')); setTimeout(() => { refresh('report-archive'); refresh('report-schedules'); }, 3000); },
        onError: (e) => showApiError(e),
    });
    const toggleSchedule = useMutation({
        mutationFn: (s: ReportSchedule) => reportsApi.saveSchedule({ ...s, enabled: !s.enabled }),
        onSuccess: () => refresh('report-schedules'),
        onError: (e) => showApiError(e),
    });

    // ---- archive ----
    const download = async (a: ArchiveEntry, format: ReportFormat) => {
        try {
            const { blob, name } = await reportsApi.download(a.id, format);
            saveBlob(blob, name);
        } catch (e) {
            showApiError(e);
        }
    };
    const copyLink = async (a: ArchiveEntry, format: ReportFormat) => {
        try {
            const { path, expires_at } = await reportsApi.link(a.id, format);
            await navigator.clipboard.writeText(window.location.origin + path);
            toast.success(t('scheduledReports.link_copied', { date: fmtDate(expires_at) }));
        } catch (e) {
            showApiError(e);
        }
    };
    const removeArchive = useMutation({ mutationFn: reportsApi.deleteArchive, onSuccess: () => refresh('report-archive'), onError: (e) => showApiError(e) });

    // ---- settings and calendars ----
    const [settingsDraft, setSettingsDraft] = useState<ReportSettings | null>(null);
    const s = settingsDraft ?? settings;
    const saveSettings = useMutation({
        mutationFn: reportsApi.saveSettings,
        onSuccess: () => { setSettingsDraft(null); refresh('report-settings'); toast.success(t('scheduledReports.saved')); },
        onError: (e) => showApiError(e),
    });
    const [calDraft, setCalDraft] = useState<{ id?: number; name: string; json: string } | null>(null);
    const saveCalendar = useMutation({
        mutationFn: (c: { id?: number; name: string; json: string }) => {
            let definition: Calendar;
            try {
                definition = JSON.parse(c.json) as Calendar;
            } catch {
                return Promise.reject(new Error(t('scheduledReports.settings.bad_json')));
            }
            return reportsApi.saveCalendar({ id: c.id, name: c.name, definition });
        },
        onSuccess: () => { setCalDraft(null); refresh('report-calendars'); toast.success(t('scheduledReports.saved')); },
        onError: (e) => showApiError(e),
    });
    const removeCalendar = useMutation({ mutationFn: reportsApi.deleteCalendar, onSuccess: () => refresh('report-calendars'), onError: (e) => showApiError(e) });

    const deliveryBadge = (a: ArchiveEntry) => {
        const variant = a.delivery_status === 'sent' || a.delivery_status === 'archived' ? 'secondary' : 'destructive';
        return <Badge variant={variant} title={a.delivery.error ?? a.delivery.note ?? ''}>{t(`scheduledReports.delivery.${a.delivery_status}`, { defaultValue: a.delivery_status })}</Badge>;
    };

    if (!orgId) {
        return <p className="text-sm text-muted-foreground">{t('scheduledReports.pick_org')}</p>;
    }

    return (
        <div className="space-y-4">
            <p className="text-sm text-muted-foreground">{t('scheduledReports.intro')}</p>
            <Tabs defaultValue="templates">
                <TabsList>
                    <TabsTrigger value="templates">{t('scheduledReports.tabs.templates')}</TabsTrigger>
                    <TabsTrigger value="schedules">{t('scheduledReports.tabs.schedules')}</TabsTrigger>
                    <TabsTrigger value="archive">{t('scheduledReports.tabs.archive')}</TabsTrigger>
                    <TabsTrigger value="settings">{t('scheduledReports.tabs.settings')}</TabsTrigger>
                </TabsList>

                <TabsContent value="templates" className="space-y-3 pt-3">
                    {canManage && (
                        <div className="flex flex-wrap gap-2">
                            <Button size="sm" className="gap-1" onClick={() => setDraft({ name: '', description: '', definition: blankDefinition() })}>
                                <Plus size={14} /> {t('scheduledReports.new_template')}
                            </Button>
                            {Object.entries(meta?.shipped_templates ?? {}).map(([key, d]) => (
                                <Button key={key} size="sm" variant="outline" className="gap-1"
                                    onClick={() => setDraft({ name: d.title, description: '', definition: JSON.parse(JSON.stringify(d)) as Definition })}>
                                    <Copy size={14} /> {d.title}
                                </Button>
                            ))}
                        </div>
                    )}
                    {templatesLoading ? <PageSkeleton rows={3} /> : templatesError ? (
                        <ErrorState error={templatesError} onRetry={() => void refetchTemplates()} />
                    ) : templates.length === 0 ? (
                        <EmptyState icon={FileText} title={t('scheduledReports.no_templates')} className="rounded-md border" />
                    ) : (
                        <ul className="divide-y rounded-md border">
                            {templates.map((tpl) => (
                                <li key={tpl.id} className="flex flex-wrap items-center gap-2 p-3">
                                    <FileText size={16} className="text-muted-foreground" />
                                    <div className="flex-1 min-w-48">
                                        <div className="font-medium">{tpl.name}</div>
                                        <div className="text-xs text-muted-foreground">
                                            {tpl.definition.title} · {t('scheduledReports.n_sections', { count: tpl.definition.sections.length })}
                                            {tpl.definition.calendar ? ` · ${presets[tpl.definition.calendar]?.name ?? calendars.find((c) => `calendar:${c.id}` === tpl.definition.calendar)?.name ?? tpl.definition.calendar}` : ''}
                                        </div>
                                    </div>
                                    <Button variant="outline" size="sm" disabled={busy !== null} onClick={() => void previewTemplate(tpl, 'pdf')}>
                                        {busy === `${tpl.id}-pdf` ? t('reportsPage.preparing') : t('scheduledReports.preview_pdf')}
                                    </Button>
                                    <Button variant="outline" size="sm" disabled={busy !== null} onClick={() => void previewTemplate(tpl, 'xlsx')}>
                                        {busy === `${tpl.id}-xlsx` ? t('reportsPage.preparing') : t('scheduledReports.preview_xlsx')}
                                    </Button>
                                    {canManage && (
                                        <>
                                            <Button variant="outline" size="sm" className="gap-1" onClick={() => setRunFor({ tpl, period: { kind: 'day', offset: -1 }, emails: '' })}>
                                                <Play size={14} /> {t('scheduledReports.run_now')}
                                            </Button>
                                            <Button variant="ghost" size="icon" className="size-7" title={t('common.edit')} aria-label={t('common.edit')}
                                                onClick={() => setDraft({ id: tpl.id, name: tpl.name, description: tpl.description, definition: tpl.definition })}><Pencil size={14} /></Button>
                                            <Button variant="ghost" size="icon" className="size-7" title={t('common.delete')} aria-label={t('common.delete')}
                                                onClick={() => void confirmAction({ title: t('scheduledReports.delete_template', { name: tpl.name }), description: t('scheduledReports.delete_template_desc'), destructive: true })
                                                    .then((ok) => ok && removeTemplate.mutate(tpl.id))}><Trash2 size={14} /></Button>
                                        </>
                                    )}
                                </li>
                            ))}
                        </ul>
                    )}
                </TabsContent>

                <TabsContent value="schedules" className="space-y-3 pt-3">
                    {canManage && (
                        <Button size="sm" className="gap-1" disabled={templates.length === 0} onClick={() => setSched(newSchedule())}>
                            <Plus size={14} /> {t('scheduledReports.new_schedule')}
                        </Button>
                    )}
                    {schedules.length === 0 ? (
                        <EmptyState icon={CalendarClock} title={t('scheduledReports.no_schedules')} className="rounded-md border"
                            action={canManage && templates.length > 0 ? (
                                <Button size="sm" className="gap-1" onClick={() => setSched(newSchedule())}><Plus size={14} aria-hidden /> {t('scheduledReports.new_schedule')}</Button>
                            ) : undefined} />
                    ) : (
                        <ul className="divide-y rounded-md border">
                            {schedules.map((sc) => (
                                <li key={sc.id} className="flex flex-wrap items-center gap-2 p-3">
                                    <CalendarClock size={16} className="text-muted-foreground" />
                                    <div className="flex-1 min-w-48">
                                        <div className="font-medium flex items-center gap-2">
                                            {sc.name}
                                            {!sc.enabled && <Badge variant="outline">{t('scheduledReports.paused')}</Badge>}
                                        </div>
                                        <div className="text-xs text-muted-foreground">
                                            {sc.template_name} · <span className="font-mono">{sc.cron}</span> · {t(`scheduledReports.period.${sc.period.kind}`)}
                                            {sc.period.kind !== 'custom' && ` (${sc.period.offset === 0 ? t('scheduledReports.period.current') : t('scheduledReports.period.previous')})`}
                                            {' · '}{sc.formats.join(', ').toUpperCase()}
                                            {' · '}{t('scheduledReports.n_recipients', { count: sc.recipients.user_ids.length + sc.recipients.emails.length })}
                                        </div>
                                        <div className="text-xs text-muted-foreground">
                                            {t('scheduledReports.next_run')}: {sc.enabled ? fmtDate(sc.next_run_at) : '—'}
                                            {sc.last_status && ` · ${t('scheduledReports.last_status')}: ${sc.last_status}`}
                                        </div>
                                    </div>
                                    {canManage && (
                                        <>
                                            <Button variant="outline" size="sm" className="gap-1" onClick={() => runSchedule.mutate(sc.id)}>
                                                <Play size={14} /> {t('scheduledReports.run_now')}
                                            </Button>
                                            <Switch checked={sc.enabled} onCheckedChange={() => toggleSchedule.mutate(sc)} title={t('scheduledReports.enabled')} aria-label={t('scheduledReports.enabled')} />
                                            <Button variant="ghost" size="icon" className="size-7" title={t('common.edit')} aria-label={t('common.edit')}
                                                onClick={() => setSched({ ...sc, emailsText: sc.recipients.emails.join(', ') })}><Pencil size={14} /></Button>
                                            <Button variant="ghost" size="icon" className="size-7" title={t('common.delete')} aria-label={t('common.delete')}
                                                onClick={() => void confirmAction({ title: t('scheduledReports.delete_schedule', { name: sc.name }), destructive: true })
                                                    .then((ok) => ok && removeSchedule.mutate(sc.id))}><Trash2 size={14} /></Button>
                                        </>
                                    )}
                                </li>
                            ))}
                        </ul>
                    )}
                </TabsContent>

                <TabsContent value="archive" className="pt-3">
                    {archive.length === 0 ? (
                        <EmptyState icon={Download} title={t('scheduledReports.no_archive')} className="rounded-md border" />
                    ) : (
                        <div className="overflow-x-auto rounded-md border">
                            <table className="w-full text-sm">
                                <thead className="bg-muted/50 text-xs text-muted-foreground">
                                    <tr>
                                        <th className="p-2 text-left">{t('scheduledReports.archive.title')}</th>
                                        <th className="p-2 text-left">{t('scheduledReports.archive.period')}</th>
                                        <th className="p-2 text-left">{t('scheduledReports.archive.generated')}</th>
                                        <th className="p-2 text-left">{t('scheduledReports.archive.delivery')}</th>
                                        <th className="p-2 text-right">{t('scheduledReports.archive.files')}</th>
                                    </tr>
                                </thead>
                                <tbody className="divide-y">
                                    {archive.map((a) => (
                                        <tr key={a.id}>
                                            <td className="p-2">{a.title}</td>
                                            <td className="p-2 text-xs">{fmtDate(a.period_from)} – {fmtDate(a.period_to)}<div className="text-muted-foreground">{a.timezone}</div></td>
                                            <td className="p-2 text-xs">{fmtDate(a.created_at)}</td>
                                            <td className="p-2">{deliveryBadge(a)}</td>
                                            <td className="p-2">
                                                <div className="flex justify-end gap-1">
                                                    {a.files.map((f) => (
                                                        <span key={f.format} className="inline-flex">
                                                            <Button variant="outline" size="sm" className="gap-1 h-7" onClick={() => void download(a, f.format)}>
                                                                <Download size={12} /> {f.format.toUpperCase()} <span className="text-muted-foreground">{humanSize(f.size)}</span>
                                                            </Button>
                                                            <Button variant="ghost" size="icon" className="size-7" title={t('scheduledReports.copy_link')}
                                                                onClick={() => void copyLink(a, f.format)}><Link2 size={12} /></Button>
                                                        </span>
                                                    ))}
                                                    {canManage && (
                                                        <Button variant="ghost" size="icon" className="size-7" title={t('common.delete')} aria-label={t('common.delete')}
                                                            onClick={() => void confirmAction({ title: t('scheduledReports.delete_archive'), destructive: true })
                                                                .then((ok) => ok && removeArchive.mutate(a.id))}><Trash2 size={12} /></Button>
                                                    )}
                                                </div>
                                            </td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    )}
                </TabsContent>

                <TabsContent value="settings" className="space-y-6 pt-3">
                    {s && (
                        <div className="grid grid-cols-1 md:grid-cols-2 gap-3 max-w-3xl">
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.settings.timezone')}</Label>
                                <Input value={s.timezone} placeholder={meta?.server_timezone ?? 'Europe/Rome'} disabled={!canManage}
                                    onChange={(e) => setSettingsDraft({ ...s, timezone: e.target.value })} />
                                <p className="text-xs text-muted-foreground">{t('scheduledReports.settings.timezone_hint')}</p>
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.settings.retention')}</Label>
                                <Input type="number" min={1} max={3650} value={s.retention_days} disabled={!canManage}
                                    onChange={(e) => setSettingsDraft({ ...s, retention_days: Number(e.target.value) })} />
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.settings.threshold')}</Label>
                                <Input type="number" min={0} value={s.link_threshold_kb} disabled={!canManage}
                                    onChange={(e) => setSettingsDraft({ ...s, link_threshold_kb: Number(e.target.value) })} />
                                <p className="text-xs text-muted-foreground">{t('scheduledReports.settings.threshold_hint')}</p>
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.settings.link_ttl')}</Label>
                                <Input type="number" min={1} max={2160} value={s.link_ttl_hours} disabled={!canManage}
                                    onChange={(e) => setSettingsDraft({ ...s, link_ttl_hours: Number(e.target.value) })} />
                            </div>
                            {sites.length > 0 && (
                                <div className="md:col-span-2 space-y-2">
                                    <Label>{t('scheduledReports.settings.site_timezones')}</Label>
                                    {sites.map((site) => (
                                        <div key={site.id} className="flex items-center gap-2">
                                            <span className="w-48 text-sm truncate">{site.name}</span>
                                            <Input className="h-8 max-w-xs" value={s.site_timezones[String(site.id)] ?? ''} disabled={!canManage}
                                                placeholder={s.timezone || meta?.server_timezone}
                                                onChange={(e) => {
                                                    const z = { ...s.site_timezones };
                                                    if (e.target.value) z[String(site.id)] = e.target.value; else delete z[String(site.id)];
                                                    setSettingsDraft({ ...s, site_timezones: z });
                                                }} />
                                        </div>
                                    ))}
                                </div>
                            )}
                            {canManage && (
                                <div className="md:col-span-2">
                                    <Button size="sm" disabled={!settingsDraft} onClick={() => settingsDraft && saveSettings.mutate(settingsDraft)}>{t('common.save')}</Button>
                                </div>
                            )}
                        </div>
                    )}

                    <div className="space-y-2 max-w-3xl">
                        <h4 className="font-semibold text-sm">{t('scheduledReports.settings.calendars')}</h4>
                        <p className="text-xs text-muted-foreground">{t('scheduledReports.settings.calendars_hint')}</p>
                        <ul className="divide-y rounded-md border">
                            {Object.entries(presets).map(([k, p]) => (
                                <li key={k} className="flex items-center gap-2 p-2 text-sm">
                                    <span className="flex-1">{p.name} <Badge variant="outline">{t('scheduledReports.settings.preset')}</Badge></span>
                                    <span className="text-xs text-muted-foreground">{p.calendar.bands.map((b) => b.key).join(' / ')}</span>
                                    {canManage && (
                                        <Button variant="ghost" size="sm" className="gap-1"
                                            onClick={() => setCalDraft({ name: `${p.name} (${t('scheduledReports.settings.copy')})`, json: JSON.stringify(p.calendar, null, 2) })}>
                                            <Copy size={12} /> {t('scheduledReports.settings.copy')}
                                        </Button>
                                    )}
                                </li>
                            ))}
                            {calendars.map((c) => (
                                <li key={c.id} className="flex items-center gap-2 p-2 text-sm">
                                    <span className="flex-1">{c.name}</span>
                                    <span className="text-xs text-muted-foreground">{c.definition.bands.map((b) => b.key).join(' / ')}</span>
                                    {canManage && (
                                        <>
                                            <Button variant="ghost" size="icon" className="size-7" title={t('common.edit')} aria-label={t('common.edit')}
                                                onClick={() => setCalDraft({ id: c.id, name: c.name, json: JSON.stringify(c.definition, null, 2) })}><Pencil size={12} /></Button>
                                            <Button variant="ghost" size="icon" className="size-7" title={t('common.delete')} aria-label={t('common.delete')}
                                                onClick={() => void confirmAction({ title: t('scheduledReports.settings.delete_calendar', { name: c.name }), destructive: true })
                                                    .then((ok) => ok && removeCalendar.mutate(c.id))}><Trash2 size={12} /></Button>
                                        </>
                                    )}
                                </li>
                            ))}
                        </ul>
                    </div>
                </TabsContent>
            </Tabs>

            <Dialog open={!!draft} onOpenChange={(o) => !o && setDraft(null)}>
                <DialogContent className="max-w-4xl max-h-[90vh] overflow-y-auto">
                    <DialogHeader><DialogTitle>{draft?.id ? t('scheduledReports.edit_template') : t('scheduledReports.new_template')}</DialogTitle></DialogHeader>
                    {draft && <TemplateEditor draft={draft} onChange={setDraft} tags={tags} sites={sites} presets={presets} calendars={calendars} />}
                    <DialogFooter className="gap-2">
                        <Button variant="outline" onClick={() => setDraft(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!draft || saveTemplate.isPending} onClick={() => draft && saveTemplate.mutate(draft)}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={!!sched} onOpenChange={(o) => !o && setSched(null)}>
                <DialogContent className="max-w-2xl max-h-[90vh] overflow-y-auto">
                    <DialogHeader><DialogTitle>{sched?.id ? t('scheduledReports.edit_schedule') : t('scheduledReports.new_schedule')}</DialogTitle></DialogHeader>
                    {sched && (
                        <div className="grid gap-3">
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.schedule.name')}</Label>
                                <Input value={sched.name} onChange={(e) => setSched({ ...sched, name: e.target.value })} />
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.schedule.template')}</Label>
                                <select className={selectClass} value={sched.template_id} onChange={(e) => setSched({ ...sched, template_id: Number(e.target.value) })}>
                                    {templates.map((tpl) => <option key={tpl.id} value={tpl.id}>{tpl.name}</option>)}
                                </select>
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.schedule.when')}</Label>
                                <div className="flex flex-wrap gap-2">
                                    {cronPresets.map((p) => (
                                        <Button key={p.key} type="button" size="sm" variant={sched.cron === p.cron ? 'default' : 'outline'}
                                            onClick={() => setSched({ ...sched, cron: p.cron })}>{t(`scheduledReports.cron.${p.key}`)}</Button>
                                    ))}
                                </div>
                                <Input className="font-mono" value={sched.cron} onChange={(e) => setSched({ ...sched, cron: e.target.value })} />
                                <p className="text-xs text-muted-foreground">{t('scheduledReports.schedule.cron_hint')}</p>
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.schedule.period')}</Label>
                                <PeriodFields value={sched.period} onChange={(p) => setSched({ ...sched, period: p })} />
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.schedule.timezone')}</Label>
                                <Input value={sched.timezone} placeholder={settings?.timezone || meta?.server_timezone} onChange={(e) => setSched({ ...sched, timezone: e.target.value })} />
                            </div>
                            <div className="flex gap-4 text-sm">
                                {(['pdf', 'xlsx'] as const).map((f) => (
                                    <label key={f} className="flex items-center gap-1">
                                        <input type="checkbox" className="accent-primary" checked={sched.formats.includes(f)}
                                            onChange={() => setSched({ ...sched, formats: sched.formats.includes(f) ? sched.formats.filter((x) => x !== f) : [...sched.formats, f] })} />
                                        {f.toUpperCase()}
                                    </label>
                                ))}
                            </div>
                            {users.length > 0 && (
                                <div className="grid gap-1">
                                    <Label>{t('scheduledReports.schedule.users')}</Label>
                                    <div className="max-h-36 overflow-auto rounded-md border divide-y">
                                        {users.map((u) => (
                                            <label key={u.id} className="flex items-center gap-2 px-2 py-1 text-sm">
                                                <input type="checkbox" className="accent-primary" checked={sched.recipients.user_ids.includes(u.id)}
                                                    onChange={() => {
                                                        const ids = sched.recipients.user_ids;
                                                        setSched({ ...sched, recipients: { ...sched.recipients, user_ids: ids.includes(u.id) ? ids.filter((x) => x !== u.id) : [...ids, u.id] } });
                                                    }} />
                                                <span className="flex-1">{u.username}</span>
                                                <span className="text-xs text-muted-foreground">{u.email || t('scheduledReports.schedule.no_email')}</span>
                                            </label>
                                        ))}
                                    </div>
                                </div>
                            )}
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.schedule.emails')}</Label>
                                <Textarea rows={2} value={sched.emailsText} placeholder="direzione@cliente.it, energy@cliente.it"
                                    onChange={(e) => setSched({ ...sched, emailsText: e.target.value })} />
                            </div>
                            <label className="flex items-center gap-2 text-sm">
                                <Switch checked={sched.enabled} onCheckedChange={(v) => setSched({ ...sched, enabled: v })} />
                                {t('scheduledReports.enabled')}
                            </label>
                        </div>
                    )}
                    <DialogFooter className="gap-2">
                        <Button variant="outline" onClick={() => setSched(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!sched || saveSchedule.isPending} onClick={() => sched && saveSchedule.mutate(sched)}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={!!runFor} onOpenChange={(o) => !o && setRunFor(null)}>
                <DialogContent className="max-w-lg">
                    <DialogHeader><DialogTitle>{t('scheduledReports.run_title', { name: runFor?.tpl.name })}</DialogTitle></DialogHeader>
                    {runFor && (
                        <div className="grid gap-3">
                            <PeriodFields value={runFor.period} onChange={(p) => setRunFor({ ...runFor, period: p })} />
                            <div className="grid gap-1">
                                <Label>{t('scheduledReports.schedule.emails')}</Label>
                                <Textarea rows={2} value={runFor.emails} onChange={(e) => setRunFor({ ...runFor, emails: e.target.value })} />
                                <p className="text-xs text-muted-foreground">{t('scheduledReports.run_hint')}</p>
                            </div>
                        </div>
                    )}
                    <DialogFooter className="gap-2">
                        <Button variant="outline" onClick={() => setRunFor(null)}>{t('common.cancel')}</Button>
                        <Button disabled={runTemplate.isPending} onClick={() => runFor && runTemplate.mutate(runFor)}>{t('scheduledReports.run_now')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={!!calDraft} onOpenChange={(o) => !o && setCalDraft(null)}>
                <DialogContent className="max-w-4xl max-h-[90vh] overflow-y-auto">
                    <DialogHeader><DialogTitle>{t('scheduledReports.settings.calendar_edit')}</DialogTitle></DialogHeader>
                    {calDraft && (
                        <div className="grid gap-3">
                            <Input value={calDraft.name} aria-label={t('vx.cal.calendar_name')} onChange={(e) => setCalDraft({ ...calDraft, name: e.target.value })} />
                            {(() => {
                                // The week grid edits the same JSON; a draft that does not parse stays a text.
                                const parsed = parseCalendar(calDraft.json);
                                return parsed ? (
                                    <BandCalendarEditor value={parsed} onChange={(c) => setCalDraft({ ...calDraft, json: JSON.stringify(c, null, 2) })} />
                                ) : (
                                    <>
                                        <Textarea rows={18} className="font-mono text-xs" value={calDraft.json} onChange={(e) => setCalDraft({ ...calDraft, json: e.target.value })} />
                                        <p className="text-xs text-muted-foreground">{t('scheduledReports.settings.calendar_format')}</p>
                                    </>
                                );
                            })()}
                        </div>
                    )}
                    <DialogFooter className="gap-2">
                        <Button variant="outline" onClick={() => setCalDraft(null)}>{t('common.cancel')}</Button>
                        <Button disabled={saveCalendar.isPending} onClick={() => calDraft && saveCalendar.mutate(calDraft)}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
