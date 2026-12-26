import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { TagStorage } from '@/api/history';
import { ArrowDown, ArrowUp } from '@/components/icons';
import { Checkbox } from '@/components/ui/checkbox';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { formatInstant, formatNumber, MISSING, withUnit } from '@/lib/historyFormat';
import { timeAgo } from '@/lib/relativeTime';
import { decimalsIn, hasDeadband, storageState, timeWords } from '@/lib/storageSettings';
import { cn } from '@/lib/utils';
import type { StorageSort } from './storageList';

const None = () => <span className="text-muted-foreground">{MISSING}</span>;

interface Props {
    rows: TagStorage[];
    now: number;
    tz: string;
    defaultMaxS: number;
    show: (column: string) => boolean;
    sort: StorageSort;
    onSort: (by: StorageSort['by']) => void;
    /** Undefined for who may only look. */
    picked?: ReadonlySet<number>;
    onPick: (ids: number[], on: boolean) => void;
    onOpen: (tag: TagStorage) => void;
}

/** The tags, how each is stored and what that has made. */
export function StorageTable({ rows, now, tz, defaultMaxS, show, sort, onSort, picked, onPick, onOpen }: Props) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const all = rows.length > 0 && rows.every((r) => picked?.has(r.id));
    const some = rows.some((r) => picked?.has(r.id));

    const head = (by: StorageSort['by'], label: string, className?: string): ReactNode => {
        const on = sort.by === by;
        const Arrow = sort.down ? ArrowDown : ArrowUp;
        return (
            <TableHead className={className} aria-sort={on ? (sort.down ? 'descending' : 'ascending') : undefined}>
                <button type="button" onClick={() => onSort(by)} className="-mx-1 inline-flex min-h-8 items-center gap-1 rounded-sm px-1 hover:text-foreground">
                    {label}{on && <Arrow size={16} aria-hidden />}
                </button>
            </TableHead>
        );
    };

    return (
        <Table>
            <TableHeader>
                <TableRow>
                    {picked && (
                        <TableHead className="w-10">
                            <Checkbox ref={(box) => { if (box) box.indeterminate = some && !all; }} checked={all} onCheckedChange={() => onPick(rows.map((r) => r.id), !all)}
                                aria-label={t('historyStorage.page.pick_all')} />
                        </TableHead>
                    )}
                    {head('name', t('historyStorage.page.col_tag'))}
                    {show('mode') && <TableHead>{t('historyStorage.page.col_mode')}</TableHead>}
                    {show('deadband') && <TableHead className="text-right">{t('historyStorage.page.col_deadband')}</TableHead>}
                    {show('least') && <TableHead>{t('historyStorage.page.col_least')}</TableHead>}
                    {show('most') && <TableHead>{t('historyStorage.page.col_most')}</TableHead>}
                    {show('line') && <TableHead>{t('historyStorage.page.col_line')}</TableHead>}
                    {show('readings') && head('readings', t('historyStorage.page.col_readings'), 'text-right')}
                    {show('last') && head('last', t('historyStorage.page.col_last'))}
                </TableRow>
            </TableHeader>
            <TableBody>
                {rows.map((r) => {
                    const state = storageState(r, now, defaultMaxS);
                    const byChange = r.historize && r.mode === 'change';
                    const most = r.max_interval_s ?? defaultMaxS;
                    return (
                        <TableRow key={r.id} data-state={picked?.has(r.id) ? 'selected' : undefined}>
                            {picked && (
                                <TableCell>
                                    <Checkbox checked={picked.has(r.id)} onCheckedChange={(v) => onPick([r.id], v === true)} aria-label={t('historyStorage.page.pick', { name: r.name })} />
                                </TableCell>
                            )}
                            <TableCell className="max-w-80">
                                <button type="button" onClick={() => onOpen(r)} className="block max-w-full rounded-sm text-left hover:underline max-sm:min-h-11">
                                    <span className="block truncate font-medium">{r.name}</span>
                                </button>
                                <span className="block truncate text-xs text-muted-foreground" title={r.path}>{r.path}</span>
                            </TableCell>
                            {show('mode') && (
                                <TableCell className="whitespace-nowrap">
                                    {r.historize ? t(`historyStorage.mode.${r.mode}.name`) : <span className="text-muted-foreground">{t('historyStorage.page.not_stored')}</span>}
                                </TableCell>
                            )}
                            {show('deadband') && (
                                <TableCell className="whitespace-nowrap text-right">
                                    {byChange && hasDeadband(r) && r.deadband > 0 ? withUnit(formatNumber(r.deadband, decimalsIn(r.deadband), lang), r.unit) : <None />}
                                </TableCell>
                            )}
                            {show('least') && <TableCell className="whitespace-nowrap">{r.historize && r.min_interval_ms > 0 ? timeWords(r.min_interval_ms, lang, t) : <None />}</TableCell>}
                            {show('most') && (
                                <TableCell className={cn('whitespace-nowrap', r.max_interval_s === null && 'text-muted-foreground')}>
                                    {!byChange ? <None /> : most > 0 ? timeWords(most * 1000, lang, t) : t('historyStorage.fields.most_never_short')}
                                </TableCell>
                            )}
                            {show('line') && (
                                <TableCell className={cn('whitespace-nowrap', r.trend_line === 'auto' && 'text-muted-foreground')}>
                                    {t(`historyStorage.line.${r.line}`)}
                                </TableCell>
                            )}
                            {show('readings') && (
                                <TableCell className="whitespace-nowrap text-right">
                                    {/* 0 with a reading of an hour ago: what came late is not counted yet. */}
                                    {r.readings_24h > 0 || state === 'silent' ? formatNumber(r.readings_24h, 0, lang) : <None />}
                                    {state === 'many' && <StatusBadge tone="warning" className="ml-2">{t('historyStorage.state.many')}</StatusBadge>}
                                </TableCell>
                            )}
                            {show('last') && (
                                <TableCell className="whitespace-nowrap">
                                    {state === 'never' ? <StatusBadge tone="warning">{t('historyStorage.state.never')}</StatusBadge>
                                        : r.last_at === null ? <None />
                                            : <span title={formatInstant(r.last_at, tz, lang, 'second')} className={cn(state === 'silent' && 'text-status-warning')}>{timeAgo(r.last_at, lang, now)}</span>}
                                </TableCell>
                            )}
                        </TableRow>
                    );
                })}
            </TableBody>
        </Table>
    );
}
