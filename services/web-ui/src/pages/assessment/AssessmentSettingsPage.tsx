import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BookOpen, Plus, ShieldCheck, Trash2, UserCheck } from 'lucide-react';
import { assessmentApi, type Question } from '@/api/assessment';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { usersApi } from '@/api/users';
import { tx } from '@/lib/assessment';
import { showApiError } from '@/lib/api-error-handler';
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
    const [cq, setCq] = useState({ framework: 'quickcheck', id: 'C-', text: '', guidance: '', remediation: '', weight: 3 });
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
    const saveCustom = useMutation({
        mutationFn: () => {
            const q: Partial<Question> = { id: cq.id.trim(), weight: cq.weight, text: { it: cq.text, en: '' }, guidance: { it: cq.guidance, en: '' },
                remediation: { it: cq.remediation, en: '' } };
            if (!lang.startsWith('it')) {
                q.text = { it: '', en: cq.text };
                q.guidance = { it: '', en: cq.guidance };
                q.remediation = { it: '', en: cq.remediation };
            }
            return assessmentApi.saveCustom(org as number, { framework: cq.framework, active: true, question: q });
        },
        onSuccess: () => { setCq((c) => ({ ...c, id: 'C-', text: '', guidance: '', remediation: '' })); void qc.invalidateQueries({ queryKey: ['asm', 'custom', org] }); void qc.invalidateQueries({ queryKey: ['asm-frameworks'] }); },
        onError: (e) => showApiError(e, t('asm.set.custom_failed')),
    });
    const toggleCustom = useMutation({
        mutationFn: ({ id, framework, active, question }: { id: number; framework: string; active: boolean; question: Question }) =>
            assessmentApi.saveCustom(org as number, { framework, active, question }, id),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['asm', 'custom', org] }),
    });
    const delCustom = useMutation({
        mutationFn: (id: number) => assessmentApi.deleteCustom(org as number, id),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['asm', 'custom', org] }),
        onError: (e) => showApiError(e, t('asm.set.custom_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const candidates = (users.data ?? []).filter((u) => !(assigned.data ?? []).some((a) => a.user_id === u.id) && !(u.role === 'admin' && !u.org_id));
    return (
        <div className="space-y-8">
            <PageHeader title={t('asm.set.title')} icon={ShieldCheck} description={t('asm.set.help')} secondaryActions={<OrgPicker />} />
            <Section title={t('asm.set.assessors')} description={t('asm.set.assessors_help')}>
                <QueryState isLoading={assigned.isLoading} error={assigned.error} onRetry={() => void assigned.refetch()}>
                    {(assigned.data ?? []).length === 0 ? <EmptyState icon={UserCheck} title={t('asm.set.no_assessors')} className="rounded-md border" /> : (
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader><TableRow><TableHead>{t('asm.set.user')}</TableHead><TableHead>{t('asm.set.role')}</TableHead>
                                    <TableHead>{t('asm.set.home')}</TableHead><TableHead><span className="sr-only">{t('asm.actions_col')}</span></TableHead></TableRow></TableHeader>
                                <TableBody>{(assigned.data ?? []).map((a) => (
                                    <TableRow key={a.user_id}>
                                        <TableCell>{a.full_name || a.username} <span className="text-xs text-muted-foreground">{a.username}</span></TableCell>
                                        <TableCell>{t(`asm.set.role_${a.role}`, { defaultValue: a.role })}</TableCell>
                                        <TableCell className="text-sm">{a.home_org || '—'}</TableCell>
                                        <TableCell>{isAdmin && <Button variant="ghost" size="icon" aria-label={t('asm.set.unassign')}
                                            onClick={async () => { if (await confirmAction({ title: t('asm.set.unassign_confirm', { name: a.full_name || a.username }), destructive: true })) unassign.mutate(a.user_id); }}>
                                            <Trash2 className="size-4" aria-hidden /></Button>}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table>
                        </div>
                    )}
                </QueryState>
                {isAdmin && (
                    <div className="flex flex-wrap items-end gap-2">
                        <div className="grid gap-1"><Label htmlFor="asm-assign">{t('asm.set.assign')}</Label>
                            <select id="asm-assign" className="h-9 min-w-64 rounded-md border border-input bg-background px-2 text-sm" value={pick} onChange={(e) => setPick(e.target.value ? Number(e.target.value) : '')}>
                                <option value="">—</option>
                                {candidates.map((u) => <option key={u.id} value={u.id}>{u.full_name || u.username} ({u.username}{u.role === 'assessor' ? ` · ${t('asm.set.role_assessor')}` : ''})</option>)}
                            </select></div>
                        <Button size="sm" disabled={!pick || assign.isPending} onClick={() => pick && assign.mutate(pick)}><Plus className="mr-1 size-4" aria-hidden />{t('asm.set.assign_btn')}</Button>
                    </div>
                )}
            </Section>

            <Section title={t('asm.set.custom')} description={t('asm.set.custom_help')}>
                {(custom.data ?? []).length > 0 && (
                    <div className="overflow-x-auto rounded-md border">
                        <Table>
                            <TableHeader><TableRow><TableHead>ID</TableHead><TableHead>{t('asm.frameworks')}</TableHead><TableHead>{t('asm.question')}</TableHead>
                                <TableHead>{t('asm.set.active')}</TableHead><TableHead><span className="sr-only">{t('asm.actions_col')}</span></TableHead></TableRow></TableHeader>
                            <TableBody>{(custom.data ?? []).map((c) => (
                                <TableRow key={c.id}>
                                    <TableCell className="font-mono text-xs">{c.question.id}</TableCell>
                                    <TableCell className="text-xs">{c.framework}</TableCell>
                                    <TableCell className="text-sm">{tx(c.question.text, lang)}</TableCell>
                                    <TableCell><input type="checkbox" aria-label={t('asm.set.active')} disabled={!writer} checked={c.active}
                                        onChange={(e) => toggleCustom.mutate({ id: c.id, framework: c.framework, active: e.target.checked, question: c.question })} /></TableCell>
                                    <TableCell>{writer && <Button variant="ghost" size="icon" aria-label={t('asm.set.custom_delete')} onClick={() => delCustom.mutate(c.id)}><Trash2 className="size-4" aria-hidden /></Button>}</TableCell>
                                </TableRow>
                            ))}</TableBody>
                        </Table>
                    </div>
                )}
                {writer && (
                    <form className="grid gap-3 rounded-md border p-3 md:grid-cols-2" onSubmit={(e) => { e.preventDefault(); saveCustom.mutate(); }}>
                        <div className="grid gap-1"><Label htmlFor="cq-fw">{t('asm.frameworks')}</Label>
                            <select id="cq-fw" className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={cq.framework} onChange={(e) => setCq({ ...cq, framework: e.target.value })}>
                                {(fws.data ?? []).map((f) => <option key={f.key} value={f.key}>{tx(f.name, lang)}</option>)}
                            </select></div>
                        <div className="grid grid-cols-2 gap-2">
                            <div className="grid gap-1"><Label htmlFor="cq-id">ID</Label><Input id="cq-id" value={cq.id} onChange={(e) => setCq({ ...cq, id: e.target.value })} /></div>
                            <div className="grid gap-1"><Label htmlFor="cq-w">{t('asm.set.weight')}</Label>
                                <select id="cq-w" className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={cq.weight} onChange={(e) => setCq({ ...cq, weight: Number(e.target.value) })}>
                                    {[1, 2, 3, 4, 5].map((w) => <option key={w} value={w}>{w}</option>)}</select></div>
                        </div>
                        <div className="grid gap-1 md:col-span-2"><Label htmlFor="cq-t">{t('asm.question')}</Label><Textarea id="cq-t" rows={2} value={cq.text} onChange={(e) => setCq({ ...cq, text: e.target.value })} /></div>
                        <div className="grid gap-1"><Label htmlFor="cq-g">{t('asm.iv.guidance')}</Label><Textarea id="cq-g" rows={2} value={cq.guidance} onChange={(e) => setCq({ ...cq, guidance: e.target.value })} /></div>
                        <div className="grid gap-1"><Label htmlFor="cq-r">{t('asm.remediation')}</Label><Textarea id="cq-r" rows={2} value={cq.remediation} onChange={(e) => setCq({ ...cq, remediation: e.target.value })} /></div>
                        <div className="md:col-span-2"><Button size="sm" type="submit" disabled={!cq.text.trim() || cq.id.trim().length < 3 || saveCustom.isPending}>
                            <Plus className="mr-1 size-4" aria-hidden />{t('asm.set.custom_add')}</Button></div>
                    </form>
                )}
            </Section>

            <Section title={t('asm.set.catalogs')} description={t('asm.set.catalogs_help')}>
                <QueryState isLoading={fws.isLoading} error={fws.error} onRetry={() => void fws.refetch()}>
                    <div className="grid gap-4 lg:grid-cols-3">
                        {(fws.data ?? []).map((f) => (
                            <article key={f.key} className="space-y-2 rounded-lg border p-4 text-sm">
                                <h3 className="flex items-start gap-2 font-semibold"><BookOpen className="mt-0.5 size-4 shrink-0" aria-hidden />{tx(f.name, lang)}</h3>
                                <p className="text-xs text-muted-foreground">v{f.version} · {t('asm.questions_count', { count: f.questions })}
                                    {f.uncertain > 0 && <> · <StatusBadge tone="warning">{t('asm.set.uncertain', { count: f.uncertain })}</StatusBadge></>}</p>
                                <p className="text-muted-foreground">{tx(f.notes, lang)}</p>
                                <ul className="space-y-1 text-xs">
                                    {f.sources.map((s) => (
                                        <li key={s.key}>{s.url ? <a href={s.url} target="_blank" rel="noreferrer noopener" className="underline">{s.title}</a> : s.title}
                                            {s.uncertain && <span className="ml-1 text-status-warning">({t('asm.iv.to_verify')})</span>}
                                            {s.note && <span className="block text-muted-foreground">{tx(s.note, lang)}</span>}</li>
                                    ))}
                                </ul>
                            </article>
                        ))}
                    </div>
                </QueryState>
            </Section>
        </div>
    );
}
