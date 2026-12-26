import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { ShieldCheck } from '@/components/icons';
import { assessmentApi, type Assessment, type GapRow, type Horizon } from '@/api/assessment';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, Toolbar } from '@/components/ui/filters';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { InfoTip, Section } from '@/components/verticals/kit';
import { usePagination } from '@/hooks/useDataTable';
import { fmtPct, tx } from '@/lib/assessment';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';
import { ActionLine } from './common';
import { LevelBar } from './Levels';

const HORIZONS: Horizon[] = ['quick_win', '3_months', '12_months'];
/** The weight of a question goes to 5, and so does the risk of a gap. */
const RISK_MAX = 5;

/** The gaps in order of weight, the plan by horizon (which filters them), the actions made from them. */
export function GapsTab({ org, a, writer }: { org: number; a: Assessment; writer: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const lang = i18n.language;
    const gaps = useQuery({ queryKey: ['asm', 'gaps', org, a.id], queryFn: () => assessmentApi.gaps(org, a.id) });
    const [picked, setPicked] = useState<string[]>([]);
    const [horizon, setHorizon] = useState<Horizon | null>(null);
    const [high, setHigh] = useState(false);
    const [undone, setUndone] = useState(false);
    const make = useMutation({
        mutationFn: (keys: string[]) => assessmentApi.actionsFromGaps(org, a.id, { keys }),
        onSuccess: (r) => { showApiSuccess(t('asm.actions_made', { count: r.length })); setPicked([]); void qc.invalidateQueries({ queryKey: ['asm'] }); },
        onError: (e) => showApiError(e, t('asm.actions_failed')),
    });
    const all: GapRow[] = useMemo(() => gaps.data?.gaps ?? [], [gaps.data]);
    const rows = useMemo(() => all.map((g, i) => ({ ...g, rank: i + 1 }))
        .filter((g) => (!horizon || g.horizon === horizon) && (!high || g.level === 'high') && (!undone || !g.action)), [all, horizon, high, undone]);
    const page = usePagination(rows, 25);
    const free = all.filter((g) => !g.action).map((g) => g.key);
    const check = (g: GapRow) => writer && !g.action && (
        <input type="checkbox" aria-label={t('asm.select_gap', { id: g.question_id })} checked={picked.includes(g.key)}
            onChange={(e) => setPicked((p) => (e.target.checked ? [...p, g.key] : p.filter((x) => x !== g.key)))} />
    );
    const answer = (g: GapRow) => `${t(`asm.value.${g.value || 'none'}`)}${g.maturity != null ? t('asm.with_maturity', { level: g.maturity }) : ''}`;
    const where = (g: GapRow) => [g.question_id, g.zone].filter(Boolean).join(', ');
    return (
        <QueryState isLoading={gaps.isLoading} error={gaps.data ? undefined : gaps.error} onRetry={() => void gaps.refetch()}>
            {all.length === 0 ? <div className="rounded-lg border bg-card"><EmptyState icon={ShieldCheck} title={t('asm.no_gaps')} description={t('asm.no_gaps_help')} /></div> : (
                <div className="space-y-6">
                    <Section title={t('asm.roadmap')} description={t('asm.roadmap_help')}>
                        <div className="grid divide-y overflow-hidden rounded-lg border bg-card sm:grid-cols-3 sm:divide-x sm:divide-y-0" role="group" aria-label={t('asm.horizon_label')}>
                            {HORIZONS.map((h) => {
                                const r = gaps.data?.roadmap.find((x) => x.key === h);
                                const on = horizon === h;
                                return (
                                    <button key={h} type="button" aria-pressed={on} onClick={() => { setHorizon(on ? null : h); page.setPage(0); }}
                                        className={cn('flex items-center justify-between gap-3 px-4 py-3 text-left transition-colors focus-visible:-outline-offset-2 sm:block', on ? 'bg-primary/10' : 'hover:bg-accent')}>
                                        <span className={cn('text-sm', on ? 'font-medium text-primary' : 'text-muted-foreground')}>{t(`asm.horizon.${h}`)}</span>
                                        <span className="text-right sm:block sm:pt-1 sm:text-left">
                                            <span className="text-2xl font-semibold leading-tight">{r?.gaps ?? 0}</span><span className="ml-1 text-sm font-medium text-muted-foreground">{t('asm.gaps_unit', { count: r?.gaps ?? 0 })}</span>
                                            <span className="block text-xs text-muted-foreground">{t('asm.horizon_line', { days: fmtPct(r?.effort_days ?? 0, lang), risk: fmtPct(r?.risk ?? 0, lang) })}</span>
                                        </span>
                                    </button>
                                );
                            })}
                        </div>
                    </Section>
                    <Section title={<span className="inline-flex items-center gap-1">{t('asm.gaps')}<InfoTip className="-my-1">{t('asm.gaps_help')}</InfoTip></span>}
                        actions={writer && free.length > 0 && (picked.length > 0 ? <>
                            <Button size="sm" variant="ghost" onClick={() => setPicked([])}>{t('asm.unselect')}</Button>
                            <Button size="sm" disabled={make.isPending} onClick={() => make.mutate(picked)}>{t('asm.actions_selected', { count: picked.length })}</Button>
                        </> : <Button size="sm" variant="outline" disabled={make.isPending} onClick={() => make.mutate(free)}>{t('asm.actions_all', { count: free.length })}</Button>)}>
                        <Toolbar>
                            <FilterChip pressed={high} onPressedChange={(v) => { setHigh(v); page.setPage(0); }} count={all.filter((g) => g.level === 'high').length}>{t('asm.kpi.high_gaps')}</FilterChip>
                            <FilterChip pressed={undone} onPressedChange={(v) => { setUndone(v); page.setPage(0); }} count={free.length}>{t('asm.without_action')}</FilterChip>
                            <Button variant="ghost" asChild className="ml-auto max-sm:ml-0"><Link to={`/assessments/actions?assessment=${a.id}`}>{t('asm.nav.actions')}</Link></Button>
                        </Toolbar>
                        {rows.length === 0 ? (
                            <div className="rounded-lg border bg-card"><EmptyState icon={ShieldCheck} title={t('empty.no_match')}
                                action={<Button variant="outline" onClick={() => { setHorizon(null); setHigh(false); setUndone(false); }}>{t('tagsPage.clear_filters')}</Button>} /></div>
                        ) : (
                            <>
                                <div className="overflow-hidden rounded-lg border bg-card max-md:hidden">
                                    <Table>
                                        <TableHeader><TableRow>
                                            {writer && <TableHead className="w-10"><span className="sr-only">{t('asm.select')}</span></TableHead>}
                                            <TableHead className="w-10 text-right">{t('asm.rank')}</TableHead><TableHead className="w-[32%]">{t('asm.gap')}</TableHead><TableHead>{t('asm.risk')}</TableHead>
                                            <TableHead className="max-xl:hidden">{t('asm.remediation')}</TableHead><TableHead>{t('asm.horizon_label')}</TableHead><TableHead className="w-44 min-w-36">{t('asm.action')}</TableHead>
                                        </TableRow></TableHeader>
                                        <TableBody>{page.visible.map((g) => (
                                            <TableRow key={g.key} className="align-top *:align-top">
                                                {writer && <TableCell>{check(g)}</TableCell>}
                                                <TableCell className="text-right text-muted-foreground">{g.rank}</TableCell>
                                                <TableCell>{tx(g.text, lang)}<span className="block text-xs text-muted-foreground">{where(g)}, {answer(g).toLowerCase()}</span></TableCell>
                                                <TableCell><span className="flex items-center gap-2 whitespace-nowrap"><span className="w-7 text-right font-semibold">{fmtPct(g.risk, lang)}</span><LevelBar value={g.risk} max={RISK_MAX} className="w-14" /></span>
                                                    <span className="block text-xs text-muted-foreground">{t(`asm.level.${g.level}`)}</span></TableCell>
                                                <TableCell className="text-muted-foreground max-xl:hidden">{tx(g.remediation, lang)}</TableCell>
                                                <TableCell className="whitespace-nowrap">{t(`asm.horizon.${g.horizon}`)}<span className="block text-xs text-muted-foreground">{t('asm.effort_days', { days: fmtPct(g.effort_days, lang) })}</span></TableCell>
                                                <TableCell>{g.action ? <Link className="text-xs hover:underline" to={`/assessments/actions?assessment=${a.id}`}><ActionLine action={g.action} /></Link> : <span className="text-muted-foreground">–</span>}</TableCell>
                                            </TableRow>
                                        ))}</TableBody>
                                    </Table>
                                </div>
                                <ul className="divide-y rounded-lg border bg-card md:hidden">{page.visible.map((g) => (
                                    <li key={g.key} className="flex gap-3 px-4 py-3 text-sm">
                                        {writer && !g.action && <span className="-m-2 grid size-10 shrink-0 place-items-center">{check(g)}</span>}
                                        <div className="min-w-0 flex-1 space-y-1">
                                            <p className="font-medium">{tx(g.text, lang)}</p>
                                            <p className="text-xs text-muted-foreground">{where(g)}, {answer(g).toLowerCase()}</p>
                                            <p className="text-muted-foreground">{tx(g.remediation, lang)}</p>
                                            <p className="flex items-center gap-2 pt-0.5"><span className="font-semibold">{fmtPct(g.risk, lang)}</span><LevelBar value={g.risk} max={RISK_MAX} className="w-14" />
                                                <span className="text-xs text-muted-foreground">{t('asm.gap_line', { level: t(`asm.level.${g.level}`).toLowerCase(), horizon: t(`asm.horizon.${g.horizon}`).toLowerCase(), days: fmtPct(g.effort_days, lang) })}</span></p>
                                            {g.action && <ActionLine action={g.action} className="block text-xs" />}
                                        </div>
                                    </li>
                                ))}</ul>
                                <DataTablePagination {...page} />
                            </>
                        )}
                    </Section>
                </div>
            )}
        </QueryState>
    );
}
