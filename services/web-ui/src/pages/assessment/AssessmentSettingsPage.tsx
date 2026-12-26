import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronRight, ListChecks, Plus, Trash2, UserCheck } from '@/components/icons';
import { assessmentApi, type FrameworkSummary, type Question } from '@/api/assessment';
import { usersApi } from '@/api/users';
import { NoOrg, OrgPicker } from '@/components/assessment/common';
import { CustomQuestionDialog } from '@/components/assessment/CustomQuestionDialog';
import { splitName } from '@/components/assessment/format';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { IconButton } from '@/components/ui/icon-button';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { showApiError } from '@/lib/api-error-handler';
import { tx } from '@/lib/assessment';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';

/**
 * Impostazioni › Moduli › Assessment: who runs the organization's
 * assessments (assessors), its own questions, the catalogs with their
 * sources and what they mark as uncertain.
 */
export default function AssessmentSettingsPage() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const { org, writer } = useAssessmentOrg();
    const isAdmin = useAuthStore((s) => s.user?.role === 'admin');
    const fws = useQuery({ queryKey: ['asm-frameworks', org], queryFn: () => assessmentApi.frameworks(org as number), enabled: !!org });
    const assigned = useQuery({ queryKey: ['asm', 'assignments', org], queryFn: () => assessmentApi.assignments(org as number), enabled: !!org });
    const users = useQuery({ queryKey: ['users'], queryFn: usersApi.list, enabled: isAdmin });
    const custom = useQuery({ queryKey: ['asm', 'custom', org], queryFn: () => assessmentApi.customQuestions(org as number), enabled: !!org });
    const [pick, setPick] = useState<number | ''>('');
    const [adding, setAdding] = useState(false);
    const assign = useMutation({
        mutationFn: (uid: number) => assessmentApi.assign(org as number, uid),
        onSuccess: () => { setPick(''); void qc.invalidateQueries({ queryKey: ['asm', 'assignments', org] }); },
        onError: (e) => showApiError(e, t('asm.set.assign_failed')),
    });
    const unassign = useMutation({
        mutationFn: (uid: number) => assessmentApi.unassign(org as number, uid),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['asm', 'assignments', org] }),
        onError: (e) => showApiError(e, t('asm.set.assign_failed')),
    });
    const toggleCustom = useMutation({
        mutationFn: ({ id, framework, active, question }: { id: number; framework: string; active: boolean; question: Question }) =>
            assessmentApi.saveCustom(org as number, { framework, active, question }, id),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['asm', 'custom', org] }),
        onError: (e) => showApiError(e, t('asm.set.custom_failed')),
    });
    const delCustom = useMutation({
        mutationFn: (id: number) => assessmentApi.deleteCustom(org as number, id),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['asm', 'custom', org] }),
        onError: (e) => showApiError(e, t('asm.set.custom_failed')),
    });
    const header = <SettingsPageHeader title={t('asm.set.title')} description={t('asm.set.help')} secondaryActions={<OrgPicker />} />;
    if (!org) return <NoOrg header={header} />;
    const candidates = (users.data ?? []).filter((u) => !(assigned.data ?? []).some((a) => a.user_id === u.id) && !(u.role === 'admin' && !u.org_id));
    const people = assigned.data ?? [];
    const questions = custom.data ?? [];
    const catalog = (key: string) => splitName((fws.data ?? []).find((f) => f.key === key)?.name, lang).short || key;
    return (
        <div className="space-y-8">
            {header}
            <Section title={t('asm.set.assessors')} description={t('asm.set.assessors_help')}>
                <QueryState isLoading={assigned.isLoading} error={assigned.data ? undefined : assigned.error} onRetry={() => void assigned.refetch()}>
                    <div className="space-y-3">
                        {people.length === 0 ? <div className="rounded-lg border bg-card"><EmptyState icon={UserCheck} title={t('asm.set.no_assessors')} description={t('asm.set.no_assessors_help')} className="py-6" /></div> : (
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader><TableRow><TableHead>{t('asm.set.user')}</TableHead><TableHead>{t('asm.set.role')}</TableHead>
                                        <TableHead>{t('asm.set.home')}</TableHead>{isAdmin && <TableHead className="w-12"><span className="sr-only">{t('asm.actions_col')}</span></TableHead>}</TableRow></TableHeader>
                                    <TableBody>{people.map((a) => (
                                        <TableRow key={a.user_id}>
                                            <TableCell><span><span className="font-medium">{a.full_name || a.username}</span>{a.full_name && <span className="block text-xs text-muted-foreground">{a.username}</span>}</span></TableCell>
                                            <TableCell>{t(`asm.set.role_${a.role}`, { defaultValue: a.role })}</TableCell>
                                            <TableCell>{a.home_org || <span className="text-muted-foreground">–</span>}</TableCell>
                                            {isAdmin && <TableCell className="text-right"><IconButton size="sm" icon={Trash2} label={t('asm.set.unassign')}
                                                onClick={async () => { if (await confirmAction({ title: t('asm.set.unassign_confirm', { name: a.full_name || a.username }), confirmLabel: t('asm.set.unassign'), destructive: true })) unassign.mutate(a.user_id); }} /></TableCell>}
                                        </TableRow>
                                    ))}</TableBody>
                                </Table>
                            </div>
                        )}
                        {isAdmin && (
                            <div className="flex flex-wrap items-center gap-2">
                                <label htmlFor="asm-assign" className="sr-only">{t('asm.set.assign')}</label>
                                <NativeSelect id="asm-assign" className="w-full sm:w-72" value={pick} onChange={(e) => setPick(e.target.value ? Number(e.target.value) : '')}>
                                    <option value="">{t('asm.set.assign_pick')}</option>
                                    {candidates.map((u) => <option key={u.id} value={u.id}>{u.full_name || u.username} ({u.username}{u.role === 'assessor' ? `, ${t('asm.set.role_assessor').toLowerCase()}` : ''})</option>)}
                                </NativeSelect>
                                <Button variant="outline" disabled={!pick || assign.isPending} onClick={() => pick && assign.mutate(pick)}>{t('asm.set.assign_btn')}</Button>
                            </div>
                        )}
                    </div>
                </QueryState>
            </Section>

            <Section title={t('asm.set.custom')} description={t('asm.set.custom_help')}
                actions={writer && questions.length > 0 && <Button variant="outline" onClick={() => setAdding(true)}><Plus className="size-4" aria-hidden />{t('asm.set.custom_new')}</Button>}>
                <QueryState isLoading={custom.isLoading} error={custom.data ? undefined : custom.error} onRetry={() => void custom.refetch()}>
                    {questions.length === 0 ? <div className="rounded-lg border bg-card"><EmptyState icon={ListChecks} title={t('asm.set.no_custom')} className="py-6"
                        action={writer ? <Button variant="outline" onClick={() => setAdding(true)}>{t('asm.set.custom_new')}</Button> : undefined} /></div> : (
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader><TableRow><TableHead className="w-[55%]">{t('asm.question')}</TableHead><TableHead>{t('asm.set.catalog')}</TableHead><TableHead className="text-right">{t('asm.set.weight')}</TableHead>
                                    <TableHead>{t('asm.set.active')}</TableHead>{writer && <TableHead className="w-12"><span className="sr-only">{t('asm.actions_col')}</span></TableHead>}</TableRow></TableHeader>
                                <TableBody>{questions.map((c) => (
                                    <TableRow key={c.id}>
                                        <TableCell><span>{tx(c.question.text, lang)}<span className="block text-xs text-muted-foreground">{c.question.id}</span></span></TableCell>
                                        <TableCell>{catalog(c.framework)}</TableCell>
                                        <TableCell className="text-right">{c.question.weight}</TableCell>
                                        <TableCell><Switch aria-label={t('asm.set.active')} disabled={!writer} checked={c.active}
                                            onCheckedChange={(on) => toggleCustom.mutate({ id: c.id, framework: c.framework, active: on, question: c.question })} /></TableCell>
                                        {writer && <TableCell className="text-right"><IconButton size="sm" icon={Trash2} label={t('asm.set.custom_delete')}
                                            onClick={async () => { if (await confirmAction({ title: t('asm.set.custom_delete_confirm', { id: c.question.id }), description: t('asm.set.custom_delete_help'), confirmLabel: t('asm.set.custom_delete'), destructive: true })) delCustom.mutate(c.id); }} /></TableCell>}
                                    </TableRow>
                                ))}</TableBody>
                            </Table>
                        </div>
                    )}
                </QueryState>
            </Section>

            <Section title={t('asm.set.catalogs')} description={t('asm.set.catalogs_help')}>
                <QueryState isLoading={fws.isLoading} error={fws.data ? undefined : fws.error} onRetry={() => void fws.refetch()}>
                    <div className="divide-y rounded-lg border bg-card">{(fws.data ?? []).map((f) => <Catalog key={f.key} f={f} />)}</div>
                </QueryState>
            </Section>
            {adding && <CustomQuestionDialog org={org} frameworks={fws.data ?? []} onClose={() => setAdding(false)} />}
        </div>
    );
}

/** A catalog in a line; opened, what it is good for and where its text comes from. */
function Catalog({ f }: { f: FrameworkSummary }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const n = splitName(f.name, lang);
    return (
        <details className="group text-sm">
            <summary className="flex cursor-pointer list-none items-start gap-3 px-4 py-3 hover:bg-accent [&::-webkit-details-marker]:hidden">
                <ChevronRight className="mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform group-open:rotate-90" aria-hidden />
                <span className="min-w-0 flex-1"><span className="block font-medium">{n.short}</span>{n.rest && <span className="block text-muted-foreground">{n.rest}</span>}</span>
                <span className="shrink-0 text-right">{t('asm.questions_count', { count: f.questions })}<span className="block text-xs text-muted-foreground">{t('asm.set.version', { version: f.version })}</span>
                    {f.uncertain > 0 && <span className="block text-xs text-muted-foreground">{t('asm.set.uncertain', { count: f.uncertain })}</span>}</span>
            </summary>
            <div className="grid grid-cols-[minmax(0,1fr)] gap-x-10 gap-y-4 px-4 pb-4 pl-11 xl:grid-cols-2">
                <p className="max-w-[70ch] whitespace-pre-line">{tx(f.notes, lang)}</p>
                <div>
                    <h3 className="font-semibold">{t('asm.set.sources')}</h3>
                    <ul className="mt-1 space-y-2">{f.sources.map((s) => (
                        <li key={s.key}>{s.url ? <a href={s.url} target="_blank" rel="noreferrer noopener" className="text-primary underline-offset-2 hover:underline">{s.title}</a> : s.title}
                            {s.uncertain && ` (${t('asm.iv.to_verify')})`}
                            {s.note && <span className="block text-muted-foreground">{tx(s.note, lang)}</span>}</li>
                    ))}</ul>
                </div>
            </div>
        </details>
    );
}
