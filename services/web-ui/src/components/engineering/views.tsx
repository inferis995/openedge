// The previews and the report of bulk engineering (docs/modules/ENGINEERING.md):
// what a plan would create, change or refuse, row by row.
import { useTranslation } from 'react-i18next';

import type { Action, DeletePlan, Plan, RenamePlan, Run } from '@/api/engineering';
import { allProblems } from '@/api/engineering';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import type { StatusTone } from '@/lib/status';
import { useProblemText } from './useProblemText';

const TONE: Record<Action, StatusTone> = {
    create: 'good', update: 'info', unchanged: 'neutral', invalid: 'critical', delete: 'warning',
};

export function ActionBadge({ action }: { action: Action }) {
    const { t } = useTranslation();
    return <StatusBadge tone={TONE[action] ?? 'neutral'}>{t(`engineering.action.${action}`)}</StatusBadge>;
}

function Counter({ label, value, tone }: { label: string; value: number; tone?: StatusTone }) {
    return (
        <div className="rounded-lg border bg-card p-3">
            <div className="text-xs text-muted-foreground">{label}</div>
            <div className={tone === 'critical' && value > 0 ? 'text-2xl font-semibold text-destructive' : 'text-2xl font-semibold'}>{value}</div>
        </div>
    );
}

export function PlanView({ plan, onlyChanges }: { plan: Plan; onlyChanges: boolean }) {
    const { t } = useTranslation();
    const problemText = useProblemText();
    const s = plan.summary;
    const problems = allProblems(plan);
    const points = onlyChanges ? plan.points.filter((p) => p.action !== 'unchanged') : plan.points;
    return (
        <div className="space-y-4">
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4 lg:grid-cols-8">
                <Counter label={t('engineering.summary.machines_create')} value={s.machines_create} />
                <Counter label={t('engineering.summary.machines_update')} value={s.machines_update} />
                <Counter label={t('engineering.summary.create')} value={s.create} />
                <Counter label={t('engineering.summary.update')} value={s.update} />
                <Counter label={t('engineering.summary.unchanged')} value={s.unchanged} />
                <Counter label={t('engineering.summary.alarms')} value={s.alarms} />
                <Counter label={t('engineering.summary.invalid')} value={s.invalid + s.machines_invalid} tone="critical" />
                <Counter label={t('engineering.summary.skipped')} value={plan.skipped ?? 0} />
            </div>
            {(plan.missing_variables?.length ?? 0) > 0 && (
                <p className="text-sm text-amber-600 dark:text-amber-400">
                    {t('engineering.missing_variables', { vars: plan.missing_variables?.join(', ') })}
                </p>
            )}
            {problems.length > 0 && (
                <div className="max-h-48 overflow-auto rounded-md border border-destructive/40 p-3 text-sm">
                    <div className="mb-1 font-medium text-destructive">{t('engineering.problems', { count: problems.length })}</div>
                    <ul className="list-disc space-y-0.5 pl-5">
                        {problems.slice(0, 200).map((p, i) => <li key={i}>{problemText(p)}</li>)}
                    </ul>
                </div>
            )}
            {plan.truncated && <p className="text-xs text-muted-foreground">{t('engineering.truncated')}</p>}
            <div className="overflow-x-auto rounded-md border">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('engineering.col.action')}</TableHead>
                            <TableHead>{t('engineering.col.line')}</TableHead>
                            <TableHead>{t('engineering.col.machine')}</TableHead>
                            <TableHead>{t('engineering.col.role')}</TableHead>
                            <TableHead>{t('engineering.col.name')}</TableHead>
                            <TableHead>{t('engineering.col.address')}</TableHead>
                            <TableHead>{t('engineering.col.type')}</TableHead>
                            <TableHead>{t('engineering.col.changes')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {points.length === 0 && (
                            <TableRow><TableCell colSpan={8} className="text-center text-muted-foreground">{t('engineering.nothing')}</TableCell></TableRow>
                        )}
                        {points.slice(0, 1000).map((p, i) => (
                            <TableRow key={`${p.line}-${p.address}-${i}`}>
                                <TableCell><ActionBadge action={p.action} /></TableCell>
                                <TableCell className="tabular-nums">{p.line}</TableCell>
                                <TableCell>{p.machine}</TableCell>
                                <TableCell className="font-mono text-xs">{p.role}</TableCell>
                                <TableCell>
                                    {p.old_alias ? <><span className="text-muted-foreground line-through">{p.old_alias}</span> → </> : null}
                                    {p.alias}
                                </TableCell>
                                <TableCell className="font-mono text-xs">{p.gateway ? `${p.gateway} · ` : ''}{p.address}</TableCell>
                                <TableCell className="text-xs">{p.data_type}{p.unit ? ` ${p.unit}` : ''}</TableCell>
                                <TableCell className="text-xs">
                                    {(p.problems ?? []).map(problemText).join('; ') || (p.changes ?? []).join(', ')}
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
        </div>
    );
}

export function RenameView({ plan }: { plan: RenamePlan }) {
    const { t } = useTranslation();
    const problemText = useProblemText();
    return (
        <div className="space-y-3">
            <p className="text-sm">{t('engineering.rename.summary', { selected: plan.selected, update: plan.update, invalid: plan.invalid })}</p>
            <div className="overflow-x-auto rounded-md border">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('engineering.col.action')}</TableHead>
                            <TableHead>{t('engineering.col.kind')}</TableHead>
                            <TableHead>{t('engineering.col.before')}</TableHead>
                            <TableHead>{t('engineering.col.after')}</TableHead>
                            <TableHead>{t('engineering.col.markers')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {plan.rows.filter((r) => r.action !== 'unchanged').slice(0, 1000).map((r) => (
                            <TableRow key={`${r.kind}-${r.id}`}>
                                <TableCell><ActionBadge action={r.action} /></TableCell>
                                <TableCell>{t(`engineering.kind.${r.kind}`)}</TableCell>
                                <TableCell>{r.before}</TableCell>
                                <TableCell>{r.after}{(r.problems ?? []).length > 0 && <div className="text-xs text-destructive">{(r.problems ?? []).map(problemText).join('; ')}</div>}</TableCell>
                                <TableCell className="font-mono text-xs">{(r.markers ?? []).join(' ')}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
        </div>
    );
}

export function DeleteView({ plan }: { plan: DeletePlan }) {
    const { t } = useTranslation();
    return (
        <div className="space-y-3">
            <p className="text-sm font-medium text-destructive">
                {t('engineering.delete.summary', { count: plan.count, machines: plan.machines?.length ?? 0 })}
            </p>
            <div className="max-h-96 overflow-auto rounded-md border">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('engineering.col.name')}</TableHead>
                            <TableHead>{t('engineering.col.address')}</TableHead>
                            <TableHead>{t('engineering.col.machine')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {plan.tags.slice(0, 1000).map((tg) => (
                            <TableRow key={tg.tag_id}>
                                <TableCell>{tg.alias}</TableCell>
                                <TableCell className="font-mono text-xs">{tg.gateway} · {tg.address}</TableCell>
                                <TableCell>{tg.machine}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
        </div>
    );
}

export function RunsTable({ runs }: { runs: Run[] }) {
    const { t } = useTranslation();
    if (runs.length === 0) return <p className="text-sm text-muted-foreground">{t('engineering.report.no_runs')}</p>;
    return (
        <div className="overflow-x-auto rounded-md border">
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('engineering.report.when')}</TableHead>
                        <TableHead>{t('engineering.report.what')}</TableHead>
                        <TableHead>{t('engineering.report.who')}</TableHead>
                        <TableHead>{t('engineering.report.outcome')}</TableHead>
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {runs.map((r) => (
                        <TableRow key={r.id}>
                            <TableCell className="whitespace-nowrap text-xs">{new Date(r.created_at).toLocaleString()}</TableCell>
                            <TableCell>{t(`engineering.kind.${r.kind}`, { defaultValue: r.kind })} · {r.source}{r.template ? ` · ${r.template}` : ''}</TableCell>
                            <TableCell>{r.username}</TableCell>
                            <TableCell className="font-mono text-xs">
                                {Object.entries(r.summary).filter(([, v]) => typeof v === 'number' && v > 0).map(([k, v]) => `${k}=${String(v)}`).join(' ')}
                            </TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </div>
    );
}
