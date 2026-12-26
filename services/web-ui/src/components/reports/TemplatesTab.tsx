import { useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { FileText, Plus } from '@/components/icons';

import {
    parseEmails, reportsApi, type Definition, type PeriodSpec, type ReportFormat, type ReportTemplate,
} from '@/api/reports';
import { sitesApi } from '@/api/sites';
import { tagsApi } from '@/api/tags';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { saveBlob } from '@/lib/download';
import { useNavigationStore } from '@/stores/useNavigationStore';
import PeriodFields from './PeriodFields';
import { canPrint, contentsText, dateTime, FORMAT_LABEL, periodProblem, templateProblems, useCanManageReports, wrongEmail } from './shared';
import TemplateEditor, { type TemplateDraft } from './TemplateEditor';

const YESTERDAY: PeriodSpec = { kind: 'day', offset: -1 };
const blankDefinition = (): Definition => ({ title: '', language: 'it', orientation: 'portrait', header: { show_organization: true, show_logo: true }, sections: [] });

/** What a report holds and how it looks, with the ready-made examples to start from. */
export default function TemplatesTab({ onArchive }: { onArchive: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const canManage = useCanManageReports();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data: meta } = useQuery({ queryKey: ['reports-meta'], queryFn: reportsApi.meta, staleTime: 3600_000 });
    const { data: templates = [], isLoading, error, refetch } = useQuery({ queryKey: ['report-templates', orgId], queryFn: reportsApi.templates });
    const { data: cal } = useQuery({ queryKey: ['report-calendars', orgId], queryFn: reportsApi.calendars });
    const { data: tags = [] } = useQuery({ queryKey: ['tags-with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
    const { data: sites = [] } = useQuery({ queryKey: ['sites-of-org', orgId], queryFn: () => (orgId ? sitesApi.getByOrg(orgId) : Promise.resolve([])) });
    const presets = meta?.preset_calendars ?? cal?.presets ?? {};
    const calendars = cal?.calendars ?? [];
    const examples = Object.entries(meta?.shipped_templates ?? {});

    const [draft, setDraft] = useState<TemplateDraft | null>(null);
    const [checked, setChecked] = useState<'save' | 'print' | null>(null);
    const form = useRef<HTMLDivElement>(null);
    const [picking, setPicking] = useState(false);
    const [runFor, setRunFor] = useState<{ tpl: ReportTemplate; period: PeriodSpec; emails: string } | null>(null);
    const [runTried, setRunTried] = useState(false);
    const runForm = useRef<HTMLDivElement>(null);
    const [busy, setBusy] = useState<string | null>(null);
    const refresh = (key: string) => void qc.invalidateQueries({ queryKey: [key] });

    const save = useMutation({
        mutationFn: (d: TemplateDraft) => reportsApi.saveTemplate(d),
        onSuccess: () => { open(null); refresh('report-templates'); toast.success(t('scheduledReports.template_saved')); },
        onError: (e) => showApiError(e),
    });
    const remove = useMutation({
        mutationFn: reportsApi.deleteTemplate,
        onSuccess: () => { refresh('report-templates'); refresh('report-schedules'); },
        onError: (e) => showApiError(e),
    });
    const run = useMutation({
        mutationFn: (r: { tpl: ReportTemplate; period: PeriodSpec; emails: string }) =>
            reportsApi.runTemplate(r.tpl.id, r.period, { user_ids: [], emails: parseEmails(r.emails) }, ['pdf', 'xlsx']),
        onSuccess: () => {
            setRunFor(null);
            toast.success(t('scheduledReports.queued'), { action: { label: t('scheduledReports.go_archive'), onClick: onArchive } });
            setTimeout(() => refresh('report-archive'), 3000);
        },
        onError: (e) => showApiError(e),
    });

    /** Yesterday's report as a file, from the saved template or from the draft on screen. */
    const preview = async (key: string, format: ReportFormat, make: () => Promise<{ blob: Blob; name: string }>) => {
        setBusy(`${key}-${format}`);
        try {
            const { blob, name } = await make();
            saveBlob(blob, name);
        } catch (e) {
            showApiError(e, t('scheduledReports.preview_failed'));
        } finally {
            setBusy(null);
        }
    };
    const previewLabel = (key: string, format: ReportFormat) =>
        (busy === `${key}-${format}` ? t('reportsPage.preparing') : t(`scheduledReports.preview_${format}`));

    const open = (d: TemplateDraft | null) => { setChecked(null); setDraft(d); };
    /** Does what is asked of the draft, or marks what is missing and goes to the first of it. */
    const withDraft = (what: 'save' | 'print', go: (d: TemplateDraft) => void) => {
        if (!draft) return;
        const p = templateProblems(draft.name, draft.definition);
        if (canPrint(p) && (what === 'print' || !p.name)) {
            setChecked(null);
            go(draft);
            return;
        }
        flushSync(() => setChecked(what));
        const first = form.current?.querySelector<HTMLElement>('[aria-invalid="true"], [data-missing="true"]');
        first?.focus();
        first?.scrollIntoView?.({ block: 'center' });
    };

    const notAnEmail = wrongEmail(runFor?.emails ?? '');
    const askRun = (tpl: ReportTemplate) => { setRunTried(false); setRunFor({ tpl, period: YESTERDAY, emails: '' }); };
    const startRun = () => {
        if (!runFor) return;
        if (!periodProblem(runFor.period) && !notAnEmail) {
            run.mutate(runFor);
            return;
        }
        flushSync(() => setRunTried(true));
        runForm.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
    };

    const calendarName = (ref: string) => presets[ref]?.name ?? calendars.find((c) => `calendar:${c.id}` === ref)?.name ?? ref;
    const newTemplate = () => open({ name: '', description: '', definition: blankDefinition() });
    const actions = canManage && (
        <div className="flex flex-wrap gap-2">
            {examples.length > 0 && <Button variant="outline" onClick={() => setPicking(true)}>{t('scheduledReports.from_example')}</Button>}
            <Button onClick={newTemplate}><Plus size={16} aria-hidden /> {t('scheduledReports.new_template')}</Button>
        </div>
    );

    return (
        <QueryState isLoading={isLoading} error={templates.length === 0 ? error : undefined} onRetry={() => void refetch()}>
            {templates.length === 0 ? (
                <EmptyState icon={FileText} title={t('scheduledReports.no_templates')} description={t('scheduledReports.no_templates_desc')}
                    action={actions || undefined} className="rounded-lg border bg-card" />
            ) : (
                <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                        <p className="max-w-[72ch] text-sm text-muted-foreground">{t('scheduledReports.templates_intro')}</p>
                        {actions}
                    </div>
                    <Card className="overflow-hidden">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('scheduledReports.schedule.template')}</TableHead>
                                    <TableHead>{t('scheduledReports.editor.sections')}</TableHead>
                                    <TableHead>{t('scheduledReports.editor.calendar_short')}</TableHead>
                                    <TableHead>{t('scheduledReports.updated')}</TableHead>
                                    <TableHead className="w-12" />
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {templates.map((tpl) => {
                                    const key = String(tpl.id);
                                    const file = (format: ReportFormat) => void preview(key, format, () => reportsApi.previewTemplate(tpl.id, YESTERDAY, format));
                                    return (
                                        <TableRow key={tpl.id}>
                                            <TableCell>
                                                <div className="">
                                                    <p className="font-medium">{tpl.name}</p>
                                                    <p className="text-xs text-muted-foreground">{tpl.description || tpl.definition.title}</p>
                                                </div>
                                            </TableCell>
                                            <TableCell className="max-w-96">{contentsText(tpl.definition.sections, t)}</TableCell>
                                            <TableCell>{tpl.definition.calendar ? calendarName(tpl.definition.calendar) : <span className="text-muted-foreground">–</span>}</TableCell>
                                            <TableCell className="text-muted-foreground">{dateTime(tpl.updated_at, i18n.language)}</TableCell>
                                            <TableCell className="py-1">
                                                <RowActions label={tpl.name} actions={[
                                                    { id: 'pdf', label: previewLabel(key, 'pdf'), primary: true, disabled: busy !== null, onSelect: () => file('pdf') },
                                                    { id: 'xlsx', label: previewLabel(key, 'xlsx'), disabled: busy !== null, onSelect: () => file('xlsx') },
                                                    ...(canManage ? [
                                                        { id: 'run', label: t('scheduledReports.run_now'), onSelect: () => askRun(tpl) },
                                                        { id: 'edit', label: t('common.edit'), onSelect: () => open({ id: tpl.id, name: tpl.name, description: tpl.description, definition: tpl.definition }) },
                                                        {
                                                            id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true,
                                                            onSelect: () => void confirmAction({
                                                                title: t('scheduledReports.delete_template', { name: tpl.name }), description: t('scheduledReports.delete_template_desc'), destructive: true,
                                                            }).then((ok) => ok && remove.mutate(tpl.id)),
                                                        },
                                                    ] : []),
                                                ]} />
                                            </TableCell>
                                        </TableRow>
                                    );
                                })}
                            </TableBody>
                        </Table>
                    </Card>
                </div>
            )}

            <Dialog open={picking} onOpenChange={setPicking}>
                <DialogContent className="max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>{t('scheduledReports.from_example')}</DialogTitle>
                        <DialogDescription>{t('scheduledReports.from_example_desc')}</DialogDescription>
                    </DialogHeader>
                    <ul className="-mx-6 divide-y border-t max-sm:-mx-5">
                        {examples.map(([key, d]) => (
                            <li key={key}>
                                <button type="button" className="w-full px-6 py-2.5 text-left hover:bg-muted/60 focus-visible:-outline-offset-2 max-sm:px-5"
                                    onClick={() => {
                                        setPicking(false);
                                        open({ name: d.title, description: '', definition: JSON.parse(JSON.stringify(d)) as Definition });
                                    }}>
                                    <span className="block text-sm font-medium">{d.title}</span>
                                    <span className="block text-xs text-muted-foreground">{contentsText(d.sections, t)}</span>
                                </button>
                            </li>
                        ))}
                    </ul>
                </DialogContent>
            </Dialog>

            <Dialog open={!!draft} onOpenChange={(o) => !o && open(null)}>
                <DialogContent className="max-w-4xl">
                    <DialogHeader><DialogTitle>{t(draft?.id ? 'scheduledReports.edit_template' : 'scheduledReports.new_template')}</DialogTitle></DialogHeader>
                    {draft && (
                        <>
                            <div ref={form}>
                                <TemplateEditor draft={draft} onChange={setDraft} checked={checked} tags={tags} sites={sites} presets={presets} calendars={calendars} />
                            </div>
                            <DialogFooter>
                                <div className="flex items-center gap-2 max-sm:mt-1 sm:mr-auto" title={t('scheduledReports.editor.preview_hint')}>
                                    {(['pdf', 'xlsx'] as const).map((f) => (
                                        <Button key={f} variant="ghost" className="max-sm:flex-1" disabled={busy !== null}
                                            onClick={() => withDraft('print', (d) => void preview('draft', f, () => reportsApi.previewDefinition(d.definition, YESTERDAY, f)))}>
                                            {previewLabel('draft', f)}
                                        </Button>
                                    ))}
                                </div>
                                <Button variant="outline" onClick={() => open(null)}>{t('common.cancel')}</Button>
                                <Button disabled={save.isPending} onClick={() => withDraft('save', (d) => save.mutate(d))}>{t('scheduledReports.save_template')}</Button>
                            </DialogFooter>
                        </>
                    )}
                </DialogContent>
            </Dialog>

            <Dialog open={!!runFor} onOpenChange={(o) => !o && setRunFor(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{t('scheduledReports.run_title', { name: runFor?.tpl.name })}</DialogTitle>
                        <DialogDescription>{t('scheduledReports.run_hint', { formats: `${FORMAT_LABEL.pdf}, ${FORMAT_LABEL.xlsx}` })}</DialogDescription>
                    </DialogHeader>
                    {runFor && (
                        <div ref={runForm} className="space-y-4">
                            <PeriodFields value={runFor.period} checked={runTried} onChange={(period) => setRunFor({ ...runFor, period })} />
                            <Field label={t('scheduledReports.run_emails')} htmlFor="run-emails" optional hint={t('scheduledReports.schedule.emails_hint')}
                                error={runTried && notAnEmail ? t('scheduledReports.problem.email', { address: notAnEmail }) : undefined}>
                                <Textarea id="run-emails" rows={2} value={runFor.emails} aria-invalid={runTried && !!notAnEmail} onChange={(e) => setRunFor({ ...runFor, emails: e.target.value })} />
                            </Field>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setRunFor(null)}>{t('common.cancel')}</Button>
                        <Button disabled={run.isPending} onClick={startRun}>{t('scheduledReports.run_now')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </QueryState>
    );
}
