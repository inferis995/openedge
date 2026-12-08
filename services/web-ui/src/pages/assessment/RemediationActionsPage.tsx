import { useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ListChecks, Plus } from 'lucide-react';
import { assessmentApi, type ActionStatus, type RemediationAction } from '@/api/assessment';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { showApiError } from '@/lib/api-error-handler';
import { useAuthStore } from '@/stores/useAuthStore';

const STATUSES: ActionStatus[] = ['open', 'in_progress', 'done', 'cancelled'];

/**
 * Remediation actions: what is being done about the gaps — owner, due
 * date, status. Assessors and administrators manage them; the owner of an
 * action moves its status.
 */
export default function RemediationActionsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useAssessmentOrg();
    const me = useAuthStore((s) => s.user?.id);
    const [params] = useSearchParams();
    const assessmentId = Number(params.get('assessment')) || undefined;
    const [onlyOpen, setOnlyOpen] = useState(true);
    const [mine, setMine] = useState(false);
    const [newTitle, setNewTitle] = useState('');
    const list = useQuery({
        queryKey: ['asm', 'actions', org, assessmentId, onlyOpen, mine],
        queryFn: () => assessmentApi.actions(org as number, { assessment_id: assessmentId, status: onlyOpen ? 'open,in_progress' : undefined, mine }),
        enabled: !!org,
    });
    const people = useQuery({ queryKey: ['asm', 'people', org], queryFn: () => assessmentApi.people(org as number), enabled: !!org && writer });
    const update = useMutation({
        mutationFn: ({ id, body }: { id: number; body: Parameters<typeof assessmentApi.updateAction>[2] }) => assessmentApi.updateAction(org as number, id, body),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['asm'] }),
        onError: (e) => showApiError(e, t('asm.act.update_failed')),
    });
    const create = useMutation({
        mutationFn: () => assessmentApi.createAction(org as number, { title: newTitle }),
        onSuccess: () => { setNewTitle(''); void qc.invalidateQueries({ queryKey: ['asm'] }); },
        onError: (e) => showApiError(e, t('asm.act.create_failed')),
    });
    const rows: RemediationAction[] = useMemo(() => list.data ?? [], [list.data]);
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const open = rows.filter((r) => r.status === 'open' || r.status === 'in_progress');
    const lang = i18n.language;
    return (
        <div className="space-y-4">
            <PageHeader title={t('asm.act.title')} icon={ListChecks} description={t('asm.act.help')}
                breadcrumbs={[{ label: t('asm.title'), to: '/assessments' }, { label: t('asm.act.title') }]} secondaryActions={<OrgPicker />} />
            <KpiGrid>
                <KpiTile label={t('asm.act.open')} value={String(open.length)} />
                <KpiTile label={t('asm.act.overdue')} value={String(open.filter((r) => r.overdue).length)} tone={open.some((r) => r.overdue) ? 'critical' : undefined} />
                <KpiTile label={t('asm.act.effort')} value={new Intl.NumberFormat(lang, { maximumFractionDigits: 0 }).format(open.reduce((s, r) => s + r.effort_days, 0))} unit={t('asm.person_days')} />
                <KpiTile label={t('asm.act.risk')} value={new Intl.NumberFormat(lang, { maximumFractionDigits: 1 }).format(open.reduce((s, r) => s + r.risk, 0))} help={t('asm.act.risk_help')} />
            </KpiGrid>
            <div className="flex flex-wrap items-center gap-3">
                <label className="flex min-h-9 items-center gap-2 text-sm"><input type="checkbox" checked={onlyOpen} onChange={(e) => setOnlyOpen(e.target.checked)} />{t('asm.act.only_open')}</label>
                <label className="flex min-h-9 items-center gap-2 text-sm"><input type="checkbox" checked={mine} onChange={(e) => setMine(e.target.checked)} />{t('asm.act.mine')}</label>
                {assessmentId && <Link to="/assessments/actions" className="text-sm hover:underline">{t('asm.act.all_assessments')}</Link>}
                {writer && (
                    <form className="ml-auto flex gap-2" onSubmit={(e) => { e.preventDefault(); if (newTitle.trim()) create.mutate(); }}>
                        <Input value={newTitle} onChange={(e) => setNewTitle(e.target.value)} placeholder={t('asm.act.new_placeholder')} aria-label={t('asm.act.new')} className="w-64" />
                        <Button size="sm" type="submit" disabled={!newTitle.trim() || create.isPending}><Plus className="mr-1 size-4" aria-hidden />{t('asm.act.new')}</Button>
                    </form>
                )}
            </div>
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? <EmptyState icon={ListChecks} title={t('asm.act.empty')} description={t('asm.act.empty_help')} /> : (
                    <div className="overflow-x-auto rounded-md border">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('asm.act.action')}</TableHead><TableHead>{t('asm.act.owner')}</TableHead><TableHead>{t('asm.act.due')}</TableHead>
                                <TableHead>{t('asm.act.status')}</TableHead><TableHead className="text-right">{t('asm.risk')}</TableHead>
                                <TableHead className="hidden md:table-cell">{t('asm.horizon_label')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>{rows.map((r) => {
                                const canMove = writer || r.owner_id === me;
                                return (
                                    <TableRow key={r.id}>
                                        <TableCell className="min-w-72">
                                            <div className="text-sm">{r.title}</div>
                                            <div className="text-xs text-muted-foreground">
                                                {r.assessment_id ? <Link className="hover:underline" to={`/assessments/${r.assessment_id}`}>{r.assessment_number}</Link>
                                                    : r.source === 'vulnerability' ? <Link className="hover:underline" to="/ot/vulnerabilities">{t('ota.act.vulnerability')}{r.question_id ? ` ${r.question_id}` : ''}</Link>
                                                        : t('asm.act.manual')}
                                                {r.zone ? ` · ${r.zone}` : ''}
                                            </div>
                                        </TableCell>
                                        <TableCell className="text-sm">
                                            {writer ? (
                                                <select aria-label={t('asm.act.owner')} className="h-8 max-w-48 rounded-md border border-input bg-background px-2 text-sm"
                                                    value={r.owner_id ?? 0} onChange={(e) => update.mutate({ id: r.id, body: { owner_id: Number(e.target.value) } })}>
                                                    <option value={0}>—</option>
                                                    {(people.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                                                </select>
                                            ) : (r.owner || '—')}
                                        </TableCell>
                                        <TableCell>
                                            {writer ? <Input type="date" className="h-8 w-40" value={r.due_at ?? ''} aria-label={t('asm.act.due')}
                                                onChange={(e) => update.mutate({ id: r.id, body: { due_at: e.target.value } })} />
                                                : <span className="text-sm">{r.due_at ?? '—'}</span>}
                                            {r.overdue && <StatusBadge tone="critical" className="mt-1">{t('asm.act.late')}</StatusBadge>}
                                        </TableCell>
                                        <TableCell>
                                            <select aria-label={t('asm.act.status')} disabled={!canMove} className="h-8 rounded-md border border-input bg-background px-2 text-sm"
                                                value={r.status} onChange={(e) => update.mutate({ id: r.id, body: { status: e.target.value as ActionStatus } })}>
                                                {STATUSES.map((s) => <option key={s} value={s}>{t(`asm.action_status.${s}`)}</option>)}
                                            </select>
                                        </TableCell>
                                        <TableCell className="text-right tabular-nums">{new Intl.NumberFormat(lang, { maximumFractionDigits: 1 }).format(r.risk)}</TableCell>
                                        <TableCell className="hidden text-xs md:table-cell">{r.horizon ? t(`asm.horizon.${r.horizon}`) : '—'}</TableCell>
                                    </TableRow>
                                );
                            })}</TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
        </div>
    );
}
