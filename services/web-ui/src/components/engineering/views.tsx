// The previews and the report of bulk engineering (docs/modules/ENGINEERING.md):
// what a plan would create, change or refuse, row by row.
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import type { Action, DeletePlan, Plan, PointPlan, RenamePlan, Run } from '@/api/engineering';
import { allProblems } from '@/api/engineering';
import i18n from '@/i18n';
import { AlertCircle, AlertTriangle } from '@/components/icons';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import type { StatusTone } from '@/lib/status';
import { useProblemText } from './useProblemText';

const TONE: Record<Action, StatusTone> = {
    create: 'good', update: 'info', unchanged: 'neutral', invalid: 'critical', delete: 'warning',
};
const MAX_ROWS = 1000;
const MAX_PROBLEMS = 200;

export function ActionBadge({ action }: { action: Action }) {
    const { t } = useTranslation();
    return <StatusBadge tone={TONE[action] ?? 'neutral'}>{t(`engineering.action.${action}`)}</StatusBadge>;
}

const Panel = ({ children }: { children: ReactNode }) => <div className="overflow-hidden rounded-lg border bg-card">{children}</div>;

const Where = ({ gateway, address }: { gateway?: string; address?: string }) => (
    <>
        <span className="block font-mono text-xs">{address}</span>
        {gateway && <span className="block text-xs text-muted-foreground">{gateway === 'calculated' ? i18n.t('gatewaysPage.calculated_name') : gateway}</span>}
    </>
);

export function PlanView({ plan, onlyChanges }: { plan: Plan; onlyChanges: boolean }) {
    const { t } = useTranslation();
    const problemText = useProblemText();
    const s = plan.summary;
    const n = (v: number) => v.toLocaleString(i18n.language);
    const invalid = s.invalid + s.machines_invalid;
    // A gateway that is missing is a problem of every point on it: said once.
    const problems = [...new Set(allProblems(plan).map(problemText))];
    const points = onlyChanges ? plan.points.filter((p) => p.action !== 'unchanged') : plan.points;
    const changes = (p: PointPlan) => (p.problems ?? []).length > 0
        ? <span className="text-status-critical">{(p.problems ?? []).map(problemText).join('. ')}</span>
        : [...new Set((p.changes ?? []).map((c) => t([`engineering.field.${c}`, `tags.fields.${c}`], { defaultValue: c })))].join(', ');
    return (
        <div className="space-y-4">
            {problems.length > 0 && (
                <Alert variant="destructive">
                    <AlertCircle aria-hidden />
                    <AlertTitle>{t('engineering.problems', { count: problems.length })}</AlertTitle>
                    <AlertDescription>
                        <ul className="mt-1 max-h-48 space-y-0.5 overflow-y-auto">
                            {problems.slice(0, MAX_PROBLEMS).map((p) => <li key={p}>{p}</li>)}
                            {problems.length > MAX_PROBLEMS && <li>{t('engineering.problems_more', { count: problems.length - MAX_PROBLEMS })}</li>}
                        </ul>
                    </AlertDescription>
                </Alert>
            )}
            {(plan.missing_variables?.length ?? 0) > 0 && (
                <Alert variant="warning">
                    <AlertTriangle aria-hidden />
                    <AlertDescription>{t('engineering.missing_variables', { vars: plan.missing_variables?.join(', ') })}</AlertDescription>
                </Alert>
            )}
            <KpiGrid className="sm:grid-cols-4 md:grid-cols-4 xl:grid-cols-8">
                <KpiTile label={t('engineering.summary.machines_create')} value={n(s.machines_create)} />
                <KpiTile label={t('engineering.summary.machines_update')} value={n(s.machines_update)} />
                <KpiTile label={t('engineering.summary.create')} value={n(s.create)} />
                <KpiTile label={t('engineering.summary.update')} value={n(s.update)} />
                <KpiTile label={t('engineering.summary.unchanged')} value={n(s.unchanged)} />
                <KpiTile label={t('engineering.summary.alarms')} value={n(s.alarms)} />
                <KpiTile label={t('engineering.summary.skipped')} value={n(plan.skipped ?? 0)} />
                <KpiTile label={t('engineering.summary.invalid')} value={n(invalid)} tone={invalid > 0 ? 'critical' : undefined} />
            </KpiGrid>
            <Panel>
                {points.length === 0 ? <p className="px-4 py-8 text-center text-sm text-muted-foreground">{t('engineering.nothing')}</p> : (<>
                    <ul className="divide-y text-sm md:hidden">
                        {points.slice(0, MAX_ROWS).map((p, i) => (
                            <li key={`${p.line}-${p.address}-${i}`} className="space-y-0.5 px-4 py-2.5">
                                <div className="flex items-start justify-between gap-3">
                                    <span className="min-w-0 break-words font-medium">{p.alias}</span>
                                    <ActionBadge action={p.action} />
                                </div>
                                {p.old_alias && <p className="text-muted-foreground line-through">{p.old_alias}</p>}
                                <p className="text-muted-foreground">{[p.machine, p.gateway, p.data_type, p.unit].filter(Boolean).join(', ')}</p>
                                <p className="break-all font-mono text-xs">{p.address}</p>
                                {changes(p) && <p>{changes(p)}</p>}
                            </li>
                        ))}
                    </ul>
                    <div className="max-md:hidden"><Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('engineering.col.action')}</TableHead>
                                <TableHead className="text-right">{t('engineering.col.line')}</TableHead>
                                <TableHead>{t('engineering.col.name')}</TableHead>
                                <TableHead>{t('engineering.col.machine')}</TableHead>
                                <TableHead>{t('engineering.col.role')}</TableHead>
                                <TableHead>{t('engineering.col.address')}</TableHead>
                                <TableHead>{t('engineering.col.type')}</TableHead>
                                <TableHead>{t('engineering.col.changes')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {points.slice(0, MAX_ROWS).map((p, i) => (
                                <TableRow key={`${p.line}-${p.address}-${i}`}>
                                    <TableCell><ActionBadge action={p.action} /></TableCell>
                                    <TableCell className="text-right text-muted-foreground">{p.line > 0 ? p.line : '–'}</TableCell>
                                    <TableCell>
                                        <div>
                                            <span className="font-medium">{p.alias}</span>
                                            {p.old_alias && <span className="block text-xs text-muted-foreground line-through">{p.old_alias}</span>}
                                        </div>
                                    </TableCell>
                                    <TableCell>{p.machine || '–'}</TableCell>
                                    <TableCell className="font-mono text-xs">{p.role || '–'}</TableCell>
                                    <TableCell><div><Where gateway={p.gateway} address={p.address} /></div></TableCell>
                                    <TableCell className="whitespace-nowrap">
                                        <div>{p.data_type}{p.unit && <span className="text-muted-foreground"> {p.unit}</span>}</div>
                                    </TableCell>
                                    <TableCell>{changes(p) || '–'}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table></div>
                </>)}
            </Panel>
            {(plan.truncated || points.length > MAX_ROWS) && <p className="text-xs text-muted-foreground">{t('engineering.truncated')}</p>}
        </div>
    );
}

export function RenameView({ plan }: { plan: RenamePlan }) {
    const { t } = useTranslation();
    const problemText = useProblemText();
    const rows = plan.rows.filter((r) => r.action !== 'unchanged');
    const hasMarkers = rows.some((r) => (r.markers ?? []).length > 0);
    return (
        <div className="space-y-3">
            <p className="text-sm">{t('engineering.rename.summary', { selected: plan.selected, update: plan.update, invalid: plan.invalid })}</p>
            <Panel>
                {rows.length === 0 ? <p className="px-4 py-8 text-center text-sm text-muted-foreground">{t('engineering.nothing')}</p> : (<>
                    <ul className="divide-y text-sm md:hidden">
                        {rows.slice(0, MAX_ROWS).map((r) => (
                            <li key={`${r.kind}-${r.id}`} className="space-y-0.5 px-4 py-2.5">
                                <div className="flex items-start justify-between gap-3">
                                    <span className="min-w-0 break-words font-medium">{r.after}</span>
                                    <ActionBadge action={r.action} />
                                </div>
                                <p className="break-words text-muted-foreground">{t(`engineering.kind.${r.kind}`)}{r.before !== r.after && <>, <span className="line-through">{r.before}</span></>}</p>
                                {(r.markers ?? []).length > 0 && <p className="font-mono text-xs">{r.markers?.join(' ')}</p>}
                                {(r.problems ?? []).length > 0 && <p className="text-status-critical">{(r.problems ?? []).map(problemText).join('. ')}</p>}
                            </li>
                        ))}
                    </ul>
                    <div className="max-md:hidden"><Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('engineering.col.action')}</TableHead>
                                <TableHead>{t('engineering.col.kind')}</TableHead>
                                <TableHead>{t('engineering.col.before')}</TableHead>
                                <TableHead>{t('engineering.col.after')}</TableHead>
                                {hasMarkers && <TableHead>{t('engineering.col.markers')}</TableHead>}
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {rows.slice(0, MAX_ROWS).map((r) => (
                                <TableRow key={`${r.kind}-${r.id}`}>
                                    <TableCell><ActionBadge action={r.action} /></TableCell>
                                    <TableCell>{t(`engineering.kind.${r.kind}`)}</TableCell>
                                    <TableCell className="text-muted-foreground">{r.before}</TableCell>
                                    <TableCell>
                                        <div>
                                            <span className="font-medium">{r.after}</span>
                                            {(r.problems ?? []).length > 0 && <span className="block text-xs text-status-critical">{(r.problems ?? []).map(problemText).join('. ')}</span>}
                                        </div>
                                    </TableCell>
                                    {hasMarkers && <TableCell><span className="font-mono text-xs">{(r.markers ?? []).join(' ') || '–'}</span></TableCell>}
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table></div>
                </>)}
            </Panel>
        </div>
    );
}

export function DeleteView({ plan }: { plan: DeletePlan }) {
    const { t } = useTranslation();
    return (
        <div className="space-y-4">
            <Alert variant="destructive">
                <AlertTriangle aria-hidden />
                <AlertDescription className="font-medium">{t('engineering.delete.summary', { count: plan.count, machines: plan.machines?.length ?? 0 })}</AlertDescription>
            </Alert>
            <Panel>
                <ul className="divide-y text-sm md:hidden">
                    {plan.tags.slice(0, MAX_ROWS).map((tg) => (
                        <li key={tg.tag_id} className="space-y-0.5 px-4 py-2.5">
                            <p className="break-words font-medium">{tg.alias}</p>
                            <p className="text-muted-foreground">{[tg.machine, tg.gateway].filter(Boolean).join(', ')}</p>
                            <p className="break-all font-mono text-xs">{tg.address}</p>
                        </li>
                    ))}
                </ul>
                <div className="max-md:hidden"><Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('engineering.col.name')}</TableHead>
                            <TableHead>{t('engineering.col.machine')}</TableHead>
                            <TableHead>{t('engineering.col.address')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {plan.tags.slice(0, MAX_ROWS).map((tg) => (
                            <TableRow key={tg.tag_id}>
                                <TableCell className="font-medium">{tg.alias}</TableCell>
                                <TableCell>{tg.machine || '–'}</TableCell>
                                <TableCell><div><Where gateway={tg.gateway} address={tg.address} /></div></TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table></div>
            </Panel>
        </div>
    );
}

export function RunsTable({ runs }: { runs: Run[] }) {
    const { t } = useTranslation();
    if (runs.length === 0) return <p className="text-sm text-muted-foreground">{t('engineering.report.no_runs')}</p>;
    const outcome = (r: Run) => Object.entries(r.summary).filter(([, v]) => typeof v === 'number' && v > 0)
        .map(([k, v]) => `${t(`engineering.summary.${k}`, { defaultValue: k })} ${(v as number).toLocaleString(i18n.language)}`).join(', ');
    const from = (r: Run) => [r.source !== 'bulk' && t(`engineering.source.${r.source}`, { defaultValue: r.source }), r.template].filter(Boolean).join(', ');
    return (
        <Panel>
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('engineering.report.when')}</TableHead>
                        <TableHead>{t('engineering.report.what')}</TableHead>
                        <TableHead>{t('engineering.report.outcome')}</TableHead>
                        <TableHead>{t('engineering.report.who')}</TableHead>
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {runs.map((r) => (
                        <TableRow key={r.id}>
                            <TableCell className="whitespace-nowrap">{new Date(r.created_at).toLocaleString(i18n.language, { dateStyle: 'short', timeStyle: 'short' })}</TableCell>
                            <TableCell>
                                <div>
                                    <span className="font-medium">{t(`engineering.kind.${r.kind}`, { defaultValue: r.kind })}</span>
                                    {from(r) && <span className="block text-xs text-muted-foreground">{from(r)}</span>}
                                </div>
                            </TableCell>
                            <TableCell>{outcome(r) || '–'}</TableCell>
                            <TableCell>{r.username}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </Panel>
    );
}
