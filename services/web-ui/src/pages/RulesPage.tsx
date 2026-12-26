import { useCallback, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router-dom';
import { ExternalLink, History, Pencil, Plus, Search, Trash2, Workflow } from '@/components/icons';

import { type Rule, rulesApi, type RuleStateName } from '@/api/calc';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import type { StatusTone } from '@/lib/status';
import { livePoll } from '@/lib/livePoll';
import { useAuthStore } from '@/stores/useAuthStore';
import { usePagination } from '@/hooks/useDataTable';
import i18n from '@/i18n';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { ExpressionView } from '@/components/calc/ExpressionView';
import { RuleFormDialog } from '@/components/calc/RuleFormDialog';
import { RuleHistoryDialog } from '@/components/calc/RuleHistoryDialog';
import { formatMoment, formatPeriod, formatSince } from '@/components/calc/format';
import { actionText, ruleTone } from '@/components/calc/ruleText';
import { useCalcTags } from '@/components/calc/useCalcTags';

type Filter = 'active' | 'pending' | 'error' | 'off';
const FILTERS: Record<Filter, (r: Rule) => boolean> = {
    active: (r) => r.enabled && r.state.state === 'active',
    pending: (r) => r.enabled && r.state.state === 'pending',
    error: (r) => r.enabled && !!r.state.last_error,
    off: (r) => !r.enabled,
};
const STATE_TONE: Record<Exclude<RuleStateName, 'active'>, StatusTone> = { inactive: 'neutral', pending: 'info', cleared: 'good' };

/** The state in a word, and for how long. */
function RuleState({ rule: r, inline }: { rule: Rule; inline?: boolean }) {
    const { t } = useTranslation();
    const s = r.state;
    if (!r.enabled) return <StatusBadge tone="neutral">{t('rulesPage.state_off')}</StatusBadge>;
    return (
        <div className={inline ? 'flex flex-wrap items-center gap-x-2' : 'space-y-0.5'}>
            <StatusBadge tone={s.state === 'active' ? ruleTone(r) : STATE_TONE[s.state]}>{t(`rulesPage.state_${s.state}`)}</StatusBadge>
            {s.since && (
                <div className="whitespace-nowrap text-xs text-muted-foreground" title={formatMoment(s.since)}>{t('rulesPage.since', { d: formatSince(s.since) })}</div>
            )}
        </div>
    );
}

function RuleCondition({ rule: r }: { rule: Rule }) {
    const { t } = useTranslation();
    return (
        <div className="text-xs">
            <ExpressionView expression={r.condition} inputs={r.inputs} className="line-clamp-3" />
            {r.for_ms > 0 && <p className="text-muted-foreground">{t('rulesPage.for', { d: formatPeriod(r.for_ms) })}</p>}
            {r.clear_condition && (
                <p className="text-muted-foreground">{t('rulesPage.clears_when')} <ExpressionView expression={r.clear_condition} inputs={r.inputs} /></p>
            )}
            {r.state.last_error && <p className="mt-0.5 text-status-critical">{r.state.last_error}</p>}
        </div>
    );
}

const RulesPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const navigate = useNavigate();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const { data: list = [], isLoading, error: listError, refetch } = useQuery({ queryKey: ['rules'], queryFn: rulesApi.list, refetchInterval: livePoll(5000) });

    const [search, setSearch] = useState('');
    const [only, setOnly] = useState<Filter | null>(null);
    const q = search.trim().toLowerCase();
    const shown = list.filter((r) => (only === null || FILTERS[only](r))
        && (!q || [r.name, r.description, r.condition, ...r.inputs.map((i) => i.alias)].some((x) => (x ?? '').toLowerCase().includes(q))));
    const pager = usePagination(shown, 50);

    // A new dialog each time it opens, so it starts from what is saved.
    const [form, setForm] = useState<{ n: number; editing: Rule | null } | null>(null);
    const openForm = (editing: Rule | null) => setForm((f) => ({ n: (f?.n ?? 0) + 1, editing }));
    const [historyId, setHistoryId] = useState<number | null>(null);
    const history = list.find((r) => r.id === historyId);

    // The tags of the actions, by name. Most are among those the condition reads.
    const known = useMemo(() => new Map(list.flatMap((r) => r.inputs.map((i) => [i.id, i.alias] as const))), [list]);
    const unknown = list.some((r) => r.actions.some((a) => a.tag_id && !known.has(a.tag_id)));
    const tags = useCalcTags(unknown);
    const tagName = useCallback((id: number) => known.get(id) || tags.find((x) => x.id === id)?.alias || `t${id}`, [known, tags]);

    const remove = useMutation({
        mutationFn: (id: number) => rulesApi.remove(id),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['rules'] });
            showApiSuccess(t('rulesPage.deleted'));
        },
        onError: (e) => showApiError(e, t('rulesPage.delete_failed')),
    });

    const rowActions = (r: Rule): RowAction[] => [
        { id: 'events', label: t('rulesPage.events'), icon: History, onSelect: () => setHistoryId(r.id) },
        // The server refuses changes from here (409) to the rules FDD writes: they are set on the unit.
        ...(!isAdmin ? [] : r.template.startsWith('fdd:') ? [
            { id: 'fdd', label: t('rulesPage.open_fdd'), icon: ExternalLink, primary: true, onSelect: () => navigate('/fdd/equipment') },
        ] : [
            { id: 'edit', label: t('common.edit'), icon: Pencil, primary: true, onSelect: () => openForm(r) },
            { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true,
                onSelect: async () => {
                    if (await confirmAction({ title: i18n.t('ask.delete_named', { name: r.name }), destructive: true })) {
                        remove.mutate(r.id);
                    }
                } },
        ]),
    ];
    const does = (r: Rule) => r.actions.map((a, i) => <p key={i}>{actionText(a, tagName)}</p>);

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('rulesPage.title')}
                description={t('rulesPage.subtitle')}
                actions={isAdmin && (
                    <Button onClick={() => openForm(null)} data-testid="rule-new"><Plus size={16} aria-hidden /> {t('rulesPage.new')}</Button>
                )}
            />

            {isLoading ? <PageSkeleton /> : listError ? (
                <ErrorState title={t('coreTables.rules.load_error')} error={listError} onRetry={() => void refetch()} />
            ) : list.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={Workflow} title={t('coreTables.rules.empty_title')} description={t('coreTables.rules.empty_desc')}
                        action={isAdmin ? <Button onClick={() => openForm(null)}>{t('coreTables.rules.empty_cta')}</Button> : undefined} />
                </div>
            ) : (
                <div className="space-y-3">
                    <Toolbar>
                        <SearchInput value={search} onValueChange={setSearch} placeholder={t('rulesPage.search_list')} className="sm:w-80" />
                        {(Object.keys(FILTERS) as Filter[]).map((f) => {
                            const count = list.filter(FILTERS[f]).length;
                            return (count > 0 || only === f) && (
                                <FilterChip key={f} pressed={only === f} onPressedChange={(v) => setOnly(v ? f : null)} count={count}>{t(`rulesPage.filter_${f}`)}</FilterChip>
                            );
                        })}
                    </Toolbar>
                    <div className="overflow-hidden rounded-lg border bg-card">
                        {shown.length === 0 ? (
                            <EmptyState icon={Search} title={t('empty.no_match')}
                                action={<Button variant="outline" onClick={() => { setSearch(''); setOnly(null); }}>{t('rulesPage.show_all')}</Button>} />
                        ) : (
                            <>
                                <div className="max-md:hidden">
                                    <Table>
                                        <TableHeader>
                                            <TableRow>
                                                <TableHead className="w-[26%]">{t('rulesPage.name')}</TableHead>
                                                <TableHead>{t('rulesPage.state')}</TableHead>
                                                <TableHead className="w-[31%]">{t('rulesPage.condition')}</TableHead>
                                                <TableHead>{t('rulesPage.actions')}</TableHead>
                                                <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                            </TableRow>
                                        </TableHeader>
                                        <TableBody>
                                            {pager.visible.map((r) => (
                                                <TableRow key={r.id}>
                                                    <TableCell>
                                                        <p className="font-medium">{r.name}</p>
                                                        {r.description && <p className="line-clamp-2 text-xs text-muted-foreground" title={r.description}>{r.description}</p>}
                                                    </TableCell>
                                                    <TableCell><RuleState rule={r} /></TableCell>
                                                    <TableCell><RuleCondition rule={r} /></TableCell>
                                                    <TableCell>{r.actions.length === 0 ? <span className="text-muted-foreground">–</span> : does(r)}</TableCell>
                                                    <TableCell><RowActions label={r.name} actions={rowActions(r)} /></TableCell>
                                                </TableRow>
                                            ))}
                                        </TableBody>
                                    </Table>
                                </div>
                                <ul className="divide-y md:hidden">
                                    {pager.visible.map((r) => (
                                        <li key={r.id} className="space-y-1.5 px-4 py-3">
                                            <p className="font-medium">{r.name}</p>
                                            <RuleState rule={r} inline />
                                            <RuleCondition rule={r} />
                                            <div className="flex items-end justify-between gap-3">
                                                <div className="min-w-0 text-sm">{does(r)}</div>
                                                <RowActions label={r.name} actions={rowActions(r)} className="shrink-0" />
                                            </div>
                                        </li>
                                    ))}
                                </ul>
                            </>
                        )}
                    </div>
                    <DataTablePagination {...pager} />
                </div>
            )}

            {form && <RuleFormDialog key={form.n} editing={form.editing} onClose={() => setForm(null)} />}
            {history && <RuleHistoryDialog rule={history} tagName={tagName} onClose={() => setHistoryId(null)} />}
        </div>
    );
};

export default RulesPage;
