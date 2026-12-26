import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ListChecks, Plus, X } from '@/components/icons';
import { assessmentApi, type ActionStatus, type RemediationAction } from '@/api/assessment';
import { ActionDialog } from '@/components/assessment/ActionDialog';
import { NoOrg, OrgPicker } from '@/components/assessment/common';
import { ACTION_STATUSES, fmtDay } from '@/components/assessment/format';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { usePagination } from '@/hooks/useDataTable';
import { showApiError } from '@/lib/api-error-handler';
import { fmtPct } from '@/lib/assessment';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';

// A control in every row reads as text until it is pointed at.
const QUIET = 'border-transparent bg-transparent enabled:hover:border-input enabled:hover:bg-card focus:bg-card -ml-3';
const isOpen = (r: RemediationAction) => r.status === 'open' || r.status === 'in_progress';

/** The due date in the row: sent when it is whole, not at every digit of the year. */
function DueInput({ value, label, late, onSave }: { value: string; label: string; late: boolean; onSave: (v: string) => void }) {
    const [draft, setDraft] = useState(value);
    const [from, setFrom] = useState(value);
    if (from !== value) { setFrom(value); setDraft(value); }
    const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    useEffect(() => () => clearTimeout(timer.current), []);
    const send = (v: string) => {
        clearTimeout(timer.current);
        if (v !== value && (!v || v >= '2000')) onSave(v);
    };
    return <Input type="date" className={cn(QUIET, 'w-38', late && 'font-medium text-status-critical')} value={draft} aria-label={label}
        onChange={(e) => { const v = e.target.value; setDraft(v); clearTimeout(timer.current); timer.current = setTimeout(() => send(v), 900); }}
        onBlur={() => send(draft)} />;
}

/** Where the action comes from: the assessment's gap, a vulnerability, a risk, an incident, or somebody wrote it. */
function Source({ r }: { r: RemediationAction }) {
    const { t } = useTranslation();
    const [to, label] = r.assessment_id ? [`/assessments/${r.assessment_id}`, r.assessment_number]
        : r.source === 'vulnerability' ? ['/ot/vulnerabilities', `${t('ota.act.vulnerability')}${r.question_id ? ` ${r.question_id}` : ''}`]
            : r.source === 'risk' ? ['/ot/risk', t('otrisk.title')]
                : r.source === 'incident' ? ['/incidents', t('nis2.nav.incidents')] : ['', t('asm.act.manual')];
    return <>{to ? <Link className="hover:underline" to={to}>{label}</Link> : label}{r.zone && `, ${r.zone}`}</>;
}

/**
 * Remediation actions: what is being done about the gaps, who does it and by
 * when. Assessors and administrators manage them; the owner of an action
 * moves its status.
 */
export default function RemediationActionsPage() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const { org, writer } = useAssessmentOrg();
    const me = useAuthStore((s) => s.user?.id);
    const [params] = useSearchParams();
    const assessmentId = Number(params.get('assessment')) || undefined;
    const [onlyOpen, setOnlyOpen] = useState(true);
    const [mine, setMine] = useState(false);
    const [late, setLate] = useState(false);
    const [q, setQ] = useState('');
    const [editing, setEditing] = useState<number | 'new' | null>(null);
    const list = useQuery({
        queryKey: ['asm', 'actions', org, assessmentId, onlyOpen, mine],
        queryFn: () => assessmentApi.actions(org as number, { assessment_id: assessmentId, status: onlyOpen ? 'open,in_progress' : undefined, mine }),
        enabled: !!org,
        placeholderData: (prev) => prev,
    });
    const people = useQuery({ queryKey: ['asm', 'people', org], queryFn: () => assessmentApi.people(org as number), enabled: !!org && writer });
    const update = useMutation({
        mutationFn: ({ id, body }: { id: number; body: Parameters<typeof assessmentApi.updateAction>[2] }) => assessmentApi.updateAction(org as number, id, body),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['asm'] }),
        onError: (e) => showApiError(e, t('asm.act.update_failed')),
    });
    const all: RemediationAction[] = useMemo(() => list.data ?? [], [list.data]);
    const rows = useMemo(() => all.filter((r) => (!late || r.overdue)
        && (!q || `${r.title} ${r.owner} ${r.zone ?? ''} ${r.question_id ?? ''}`.toLowerCase().includes(q.toLowerCase()))), [all, late, q]);
    const page = usePagination(rows, 25);
    const header = <PageHeader title={t('asm.act.title')} description={t('asm.act.help')} breadcrumbs={[{ label: t('asm.title'), to: '/assessments' }, { label: t('asm.act.title') }]}
        secondaryActions={<OrgPicker />} actions={writer && org ? <Button onClick={() => setEditing('new')}><Plus className="size-4" aria-hidden />{t('asm.act.new')}</Button> : undefined} />;
    if (!org) return <NoOrg header={header} />;
    const open = all.filter(isOpen);
    const overdue = open.filter((r) => r.overdue).length;
    const unowned = open.filter((r) => !r.owner_id).length;
    const moves = (r: RemediationAction) => writer || r.owner_id === me;
    const edited = editing === 'new' ? null : all.find((r) => r.id === editing);
    const reset = (f: () => void) => { f(); page.setPage(0); };
    const filtered = late || mine || !!q;
    const number = assessmentId && (all.find((r) => r.assessment_id === assessmentId)?.assessment_number ?? `#${assessmentId}`);
    return (
        <div className="space-y-6">
            {header}
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()} errorTitle={t('asm.act.load_failed')}>
                <KpiGrid className="md:grid-cols-5 xl:grid-cols-5 max-md:*:last:col-span-2">
                    <KpiTile label={t('asm.act.open')} value={open.length} />
                    <KpiTile label={t('asm.act.overdue')} value={overdue} tone={overdue ? 'critical' : undefined} />
                    <KpiTile label={t('asm.act.unowned')} value={unowned} tone={unowned ? 'warning' : undefined} />
                    <KpiTile label={t('asm.act.effort')} value={new Intl.NumberFormat(lang, { maximumFractionDigits: 0 }).format(open.reduce((s, r) => s + r.effort_days, 0))} unit={t('asm.person_days')} />
                    <KpiTile label={t('asm.act.risk')} value={fmtPct(open.reduce((s, r) => s + r.risk, 0), lang)} help={t('asm.act.risk_help')} />
                </KpiGrid>
                <div className="space-y-3">
                    <Toolbar>
                        <SearchInput value={q} onValueChange={(v) => reset(() => setQ(v))} placeholder={t('asm.act.search')} />
                        <FilterChip pressed={onlyOpen} onPressedChange={(v) => reset(() => setOnlyOpen(v))}>{t('asm.act.only_open')}</FilterChip>
                        <FilterChip pressed={mine} onPressedChange={(v) => reset(() => setMine(v))}>{t('asm.act.mine')}</FilterChip>
                        <FilterChip pressed={late} onPressedChange={(v) => reset(() => setLate(v))} count={overdue}>{t('asm.act.overdue')}</FilterChip>
                        {assessmentId && <Button variant="outline" asChild><Link to="/assessments/actions" aria-label={t('asm.act.all_assessments')} title={t('asm.act.all_assessments')}>{t('asm.act.of', { number })}<X className="size-4" aria-hidden /></Link></Button>}
                    </Toolbar>
                    {rows.length === 0 ? (
                        <div className="rounded-lg border bg-card">{filtered
                            ? <EmptyState icon={ListChecks} title={t('empty.no_match')} action={<Button variant="outline" onClick={() => { setQ(''); setLate(false); setMine(false); }}>{t('tagsPage.clear_filters')}</Button>} />
                            : <EmptyState icon={ListChecks} title={t(onlyOpen ? 'asm.act.empty_open' : 'asm.act.empty')} description={t('asm.act.empty_help')}
                                action={<Button variant="outline" asChild><Link to={assessmentId ? `/assessments/${assessmentId}` : '/assessments'}>{t(assessmentId ? 'asm.act.to_assessment' : 'asm.act.to_assessments')}</Link></Button>} />}</div>
                    ) : (
                        <>
                            <div className="overflow-hidden rounded-lg border bg-card max-md:hidden">
                                <Table>
                                    <TableHeader><TableRow>
                                        <TableHead className="w-[40%]">{t('asm.act.action')}</TableHead><TableHead>{t('asm.act.owner')}</TableHead><TableHead>{t('asm.act.due')}</TableHead>
                                        <TableHead>{t('asm.act.status')}</TableHead><TableHead className="text-right">{t('asm.risk')}</TableHead><TableHead className="max-lg:hidden">{t('asm.horizon_label')}</TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>{page.visible.map((r) => (
                                        <TableRow key={r.id}>
                                            <TableCell>
                                                <button type="button" className="text-left font-medium hover:underline" onClick={() => setEditing(r.id)}>{r.title}</button>
                                                <span className="block text-xs text-muted-foreground"><Source r={r} /></span>
                                            </TableCell>
                                            <TableCell>{writer ? (
                                                <NativeSelect aria-label={t('asm.act.owner')} className={cn(QUIET, 'max-w-44', !r.owner_id && 'text-muted-foreground')} value={r.owner_id ?? 0}
                                                    onChange={(e) => update.mutate({ id: r.id, body: { owner_id: Number(e.target.value) } })}>
                                                    <option value={0}>{t('asm.act.no_owner')}</option>
                                                    {(people.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                                                    {/* Somebody who left the organization still owns it until it is given to another. */}
                                                    {!!r.owner_id && people.data && !people.data.some((p) => p.id === r.owner_id) && <option value={r.owner_id}>{r.owner}</option>}
                                                </NativeSelect>
                                            ) : (r.owner || <span className="text-muted-foreground">–</span>)}</TableCell>
                                            <TableCell className="whitespace-nowrap">
                                                {writer ? <DueInput value={r.due_at ?? ''} label={t('asm.act.due')} late={r.overdue} onSave={(v) => update.mutate({ id: r.id, body: { due_at: v } })} />
                                                    : fmtDay(r.due_at, lang) || <span className="text-muted-foreground">–</span>}
                                                {r.overdue && <span className="block text-xs font-medium text-status-critical">{t('asm.act.late')}</span>}
                                            </TableCell>
                                            <TableCell>{moves(r) ? (
                                                <NativeSelect aria-label={t('asm.act.status')} className={QUIET} value={r.status}
                                                    onChange={(e) => update.mutate({ id: r.id, body: { status: e.target.value as ActionStatus } })}>
                                                    {ACTION_STATUSES.map((s) => <option key={s} value={s}>{t(`asm.action_status.${s}`)}</option>)}
                                                </NativeSelect>
                                            ) : t(`asm.action_status.${r.status}`)}</TableCell>
                                            <TableCell className="text-right">{fmtPct(r.risk, lang)}</TableCell>
                                            <TableCell className="max-lg:hidden">{r.horizon ? t(`asm.horizon.${r.horizon}`) : <span className="text-muted-foreground">–</span>}</TableCell>
                                        </TableRow>
                                    ))}</TableBody>
                                </Table>
                            </div>
                            <ul className="divide-y rounded-lg border bg-card md:hidden">{page.visible.map((r) => (
                                <li key={r.id}>
                                    <button type="button" className="block w-full px-4 py-3 text-left" onClick={() => setEditing(r.id)}>
                                        <span className="block font-medium">{r.title}</span>
                                        <span className="mt-1 flex flex-wrap justify-between gap-x-4 text-sm">
                                            <span className={cn(!r.owner && 'text-muted-foreground')}>{r.owner || t('asm.act.no_owner')}</span><span>{t(`asm.action_status.${r.status}`)}</span>
                                        </span>
                                        {r.due_at && <span className={cn('block text-sm', r.overdue ? 'font-medium text-status-critical' : 'text-muted-foreground')}>{t(r.overdue ? 'asm.act.was_due' : 'asm.act.by', { date: fmtDay(r.due_at, lang) })}</span>}
                                    </button>
                                </li>
                            ))}</ul>
                            <DataTablePagination {...page} />
                        </>
                    )}
                </div>
            </QueryState>
            {(editing === 'new' || edited) && <ActionDialog org={org} action={edited ?? null} people={people.data ?? []} writer={writer} canMove={!edited || moves(edited)}
                source={edited && <Source r={edited} />} onClose={() => setEditing(null)} />}
        </div>
    );
}
