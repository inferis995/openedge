import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { reportsApi, type Calendar, type ReportSettings } from '@/api/reports';
import { sitesApi } from '@/api/sites';
import { RowActions } from '@/components/table/RowActions';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Textarea } from '@/components/ui/textarea';
import { Section } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { bandColor, gridFromCalendar, hoursByBand, parseCalendar } from '@/lib/bandCalendar';
import { confirmAction } from '@/lib/confirm';
import { useNavigationStore } from '@/stores/useNavigationStore';
import BandCalendarEditor from './BandCalendarEditor';
import { knownZone, useCanManageReports } from './shared';
import WeekStrip from './WeekStrip';

type CalendarDraft = { id?: number; name: string; json: string };

const Unit = ({ unit, children }: { unit: string; children: ReactNode }) => (
    <div className="flex items-center gap-2">{children}<span className="text-sm text-muted-foreground">{unit}</span></div>
);

/** One calendar of the list: its week in small, its bands with their hours, what can be done with it. */
function CalendarRow({ name, calendar, preset, action }: { name: string; calendar: Calendar; preset?: boolean; action?: ReactNode }) {
    const { t } = useTranslation();
    const hours = hoursByBand(gridFromCalendar(calendar));
    return (
        <li className="flex flex-wrap items-center gap-x-5 gap-y-3 px-4 py-3">
            <WeekStrip calendar={calendar} />
            <div className="min-w-0 flex-1 basis-60 space-y-1">
                <div className="flex flex-wrap items-center gap-2 text-sm font-medium">{name}{preset && <Badge variant="muted">{t('scheduledReports.settings.preset')}</Badge>}</div>
                <ul className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
                    {calendar.bands.map((b) => (
                        <li key={b.key} className="inline-flex items-center gap-1.5">
                            <span aria-hidden className="size-2.5 rounded-[2px]" style={{ background: bandColor(calendar, b.key) }} />
                            {b.key}<span className="text-muted-foreground">{t('vx.cal.hours_week', { n: hours[b.key] ?? 0 })}</span>
                        </li>
                    ))}
                </ul>
            </div>
            {action}
        </li>
    );
}

/** The time zone, how long the files are kept and how they travel, the calendars of the time bands. */
export default function ReportSettingsTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const canManage = useCanManageReports();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data: meta } = useQuery({ queryKey: ['reports-meta'], queryFn: reportsApi.meta, staleTime: 3600_000 });
    const { data: cal } = useQuery({ queryKey: ['report-calendars', orgId], queryFn: reportsApi.calendars });
    const { data: sites = [] } = useQuery({ queryKey: ['sites-of-org', orgId], queryFn: () => (orgId ? sitesApi.getByOrg(orgId) : Promise.resolve([])) });
    const { data: settings, isLoading, error, refetch } = useQuery({ queryKey: ['report-settings', orgId], queryFn: reportsApi.settings });
    const presets = meta?.preset_calendars ?? cal?.presets ?? {};
    const calendars = cal?.calendars ?? [];
    const refresh = (key: string) => void qc.invalidateQueries({ queryKey: [key] });

    const [draft, setDraft] = useState<ReportSettings | null>(null);
    const s = draft ?? settings;
    const set = (p: Partial<ReportSettings>) => s && setDraft({ ...s, ...p });
    const outside = (v: number, min: number, max: number) => (Number.isInteger(v) && v >= min && v <= max ? undefined : t('scheduledReports.problem.range', { min, max }));
    const badZone = (zone: string) => (knownZone(zone) ? undefined : t('scheduledReports.problem.zone'));
    const wrong = s && {
        zone: badZone(s.timezone),
        keep: outside(s.retention_days, 1, 3650),
        size: outside(s.link_threshold_kb, 0, 51200),
        ttl: outside(s.link_ttl_hours, 1, 2160),
    };
    const valid = !!s && !!wrong && Object.values(wrong).every((w) => !w) && Object.values(s.site_timezones).every(knownZone);
    const save = useMutation({
        mutationFn: reportsApi.saveSettings,
        onSuccess: () => { setDraft(null); refresh('report-settings'); toast.success(t('scheduledReports.settings.saved')); },
        onError: (e) => showApiError(e),
    });

    const [calDraft, setCalDraft] = useState<CalendarDraft | null>(null);
    const saveCalendar = useMutation({
        mutationFn: (c: CalendarDraft) => {
            let definition: Calendar;
            try {
                definition = JSON.parse(c.json) as Calendar;
            } catch {
                return Promise.reject(new Error(t('scheduledReports.settings.bad_json')));
            }
            return reportsApi.saveCalendar({ id: c.id, name: c.name, definition });
        },
        onSuccess: () => { setCalDraft(null); refresh('report-calendars'); toast.success(t('scheduledReports.settings.calendar_saved')); },
        onError: (e) => showApiError(e),
    });
    const removeCalendar = useMutation({ mutationFn: reportsApi.deleteCalendar, onSuccess: () => refresh('report-calendars'), onError: (e) => showApiError(e) });
    // The week grid edits the same JSON; a draft that does not parse stays a text.
    const parsed = calDraft ? parseCalendar(calDraft.json) : null;

    return (
        <div className="space-y-8">
            <Section title={t('scheduledReports.settings.title')}>
                <QueryState isLoading={isLoading} error={s ? undefined : error} onRetry={() => void refetch()} skeleton="form">
                    {s && wrong && (
                        <div className="rounded-lg border bg-card">
                            <div className="grid gap-x-8 gap-y-5 p-4 sm:grid-cols-2 xl:grid-cols-4">
                                <Field label={t('scheduledReports.settings.timezone')} htmlFor="rs-zone" hint={t('scheduledReports.settings.timezone_hint')} error={wrong.zone}>
                                    <Input id="rs-zone" value={s.timezone} aria-invalid={!!wrong.zone} placeholder={meta?.server_timezone ?? 'Europe/Rome'} disabled={!canManage} onChange={(e) => set({ timezone: e.target.value })} />
                                </Field>
                                <Field label={t('scheduledReports.settings.retention')} htmlFor="rs-keep" error={wrong.keep}>
                                    <Unit unit={t('scheduledReports.settings.days')}>
                                        <Input id="rs-keep" type="number" min={1} max={3650} className="w-28" aria-invalid={!!wrong.keep} value={s.retention_days || ''} disabled={!canManage} onChange={(e) => set({ retention_days: Number(e.target.value) })} />
                                    </Unit>
                                </Field>
                                <Field label={t('scheduledReports.settings.threshold')} htmlFor="rs-size" hint={t('scheduledReports.settings.threshold_hint')} error={wrong.size}>
                                    <Unit unit="KB">
                                        <Input id="rs-size" type="number" min={0} max={51200} className="w-28" aria-invalid={!!wrong.size} value={Number.isNaN(s.link_threshold_kb) ? '' : s.link_threshold_kb} disabled={!canManage}
                                            onChange={(e) => set({ link_threshold_kb: e.target.value === '' ? NaN : Number(e.target.value) })} />
                                    </Unit>
                                </Field>
                                <Field label={t('scheduledReports.settings.link_ttl')} htmlFor="rs-ttl" error={wrong.ttl}>
                                    <Unit unit={t('scheduledReports.settings.hours')}>
                                        <Input id="rs-ttl" type="number" min={1} max={2160} className="w-28" aria-invalid={!!wrong.ttl} value={s.link_ttl_hours || ''} disabled={!canManage} onChange={(e) => set({ link_ttl_hours: Number(e.target.value) })} />
                                    </Unit>
                                </Field>
                            </div>
                            {sites.length > 0 && (
                                <div className="space-y-3 border-t p-4">
                                    <p className="text-sm font-medium">{t('scheduledReports.settings.site_timezones')}</p>
                                    <div className="grid gap-x-8 gap-y-3 sm:grid-cols-2 xl:grid-cols-4">
                                        {sites.map((site) => (
                                            <Field key={site.id} label={<span className="font-normal">{site.name}</span>} htmlFor={`rs-site-${site.id}`}
                                                error={badZone(s.site_timezones[String(site.id)] ?? '')}>
                                                <Input id={`rs-site-${site.id}`} value={s.site_timezones[String(site.id)] ?? ''} aria-invalid={!knownZone(s.site_timezones[String(site.id)] ?? '')} disabled={!canManage}
                                                    placeholder={s.timezone || meta?.server_timezone}
                                                    onChange={(e) => {
                                                        const z = { ...s.site_timezones };
                                                        if (e.target.value) z[String(site.id)] = e.target.value; else delete z[String(site.id)];
                                                        set({ site_timezones: z });
                                                    }} />
                                            </Field>
                                        ))}
                                    </div>
                                </div>
                            )}
                            {canManage && (
                                <div className="flex justify-end gap-2 border-t px-4 py-3">
                                    {draft && <Button variant="outline" onClick={() => setDraft(null)}>{t('common.cancel')}</Button>}
                                    <Button disabled={!draft || !valid || save.isPending} onClick={() => draft && save.mutate(draft)}>{t('scheduledReports.settings.save')}</Button>
                                </div>
                            )}
                        </div>
                    )}
                </QueryState>
            </Section>

            <Section title={t('scheduledReports.settings.calendars')} description={t('scheduledReports.settings.calendars_hint')}>
                <ul className="divide-y rounded-lg border bg-card">
                    {calendars.map((c) => (
                        <CalendarRow key={c.id} name={c.name} calendar={c.definition} action={canManage && (
                            <RowActions label={c.name} actions={[
                                { id: 'edit', label: t('common.edit'), primary: true, onSelect: () => setCalDraft({ id: c.id, name: c.name, json: JSON.stringify(c.definition, null, 2) }) },
                                {
                                    id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true,
                                    onSelect: () => void confirmAction({ title: t('scheduledReports.settings.delete_calendar', { name: c.name }), destructive: true })
                                        .then((ok) => ok && removeCalendar.mutate(c.id)),
                                },
                            ]} />
                        )} />
                    ))}
                    {Object.entries(presets).map(([k, p]) => (
                        <CalendarRow key={k} name={p.name} calendar={p.calendar} preset action={canManage && (
                            <Button variant="outline" size="sm"
                                onClick={() => setCalDraft({ name: t('scheduledReports.settings.copy_of', { name: p.name }), json: JSON.stringify(p.calendar, null, 2) })}>
                                {t('scheduledReports.settings.copy')}
                            </Button>
                        )} />
                    ))}
                </ul>
            </Section>

            <Dialog open={!!calDraft} onOpenChange={(o) => !o && setCalDraft(null)}>
                <DialogContent className="max-w-5xl">
                    <DialogHeader><DialogTitle>{t('scheduledReports.settings.calendar_edit')}</DialogTitle></DialogHeader>
                    {calDraft && (
                        <div className="space-y-6">
                            <Field label={t('vx.cal.calendar_name')} htmlFor="cal-name" className="max-w-md" error={calDraft.name.trim() ? undefined : t('scheduledReports.name_needed')}>
                                <Input id="cal-name" value={calDraft.name} maxLength={200} aria-invalid={!calDraft.name.trim()} onChange={(e) => setCalDraft({ ...calDraft, name: e.target.value })} />
                            </Field>
                            {parsed ? (
                                <BandCalendarEditor value={parsed} onChange={(c) => setCalDraft({ ...calDraft, json: JSON.stringify(c, null, 2) })} />
                            ) : (
                                <Field label="JSON" htmlFor="cal-json" hint={t('scheduledReports.settings.calendar_format')}>
                                    <Textarea id="cal-json" rows={18} className="font-mono text-xs" value={calDraft.json} onChange={(e) => setCalDraft({ ...calDraft, json: e.target.value })} />
                                </Field>
                            )}
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setCalDraft(null)}>{t('common.cancel')}</Button>
                        <Button disabled={saveCalendar.isPending || !calDraft?.name.trim()} onClick={() => calDraft && saveCalendar.mutate(calDraft)}>{t('scheduledReports.settings.save_calendar')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
