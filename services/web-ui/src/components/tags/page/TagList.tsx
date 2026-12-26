import type { CSSProperties, ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, ArrowUpDown, History } from '@/components/icons';
import { Checkbox } from '@/components/ui/checkbox';
import { IconButton } from '@/components/ui/icon-button';
import { Skeleton } from '@/components/ui/skeleton';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import i18n from '@/i18n';
import { timeAgo } from '@/lib/relativeTime';
import { storageOfTag, storageWords } from '@/lib/storageSettings';
import { cn } from '@/lib/utils';
import type { Tag } from '@/types';
import { TagStateBadge } from './TagStateBadge';
import { absoluteTime, formatTagValue, type CurrentValue, type TagSortField, type TagState } from './tagRows';

export interface TagRowData {
    tag: Tag;
    name: string;
    gateway?: string;
    value?: CurrentValue;
    state: TagState;
    /** Alarm conditions set on the tag. */
    alarmRules: number;
    selected: boolean;
}

interface Props {
    rows: TagRowData[];
    /** The first values have come: until then every value is a skeleton, so rows do not jump. */
    valuesReady: boolean;
    show: (column: string) => boolean;
    /** The installation's longest interval between two readings, for the tags without their own. */
    defaultMaxS: number;
    /** Administrators select rows for the bulk actions. */
    selectable: boolean;
    allSelected: boolean;
    onSelectAll: () => void;
    onSelect: (id: number) => void;
    sort: { field: TagSortField | null; dir: 'asc' | 'desc' };
    onSort: (f: TagSortField) => void;
    actions: (row: TagRowData) => RowAction[];
    onHistory: (row: TagRowData) => void;
}

/**
 * The columns that stand on their own only where the panel is wide (its own
 * width, not the window's: the menu can be folded). Narrower, the gateway and
 * the address go under the name.
 */
const WIDE = 'hidden @min-[68rem]:table-cell';
const WIDTHS: [string, number][] = [
    ['value', 10], ['state', 8.5], ['updated', 5.75], ['gateway', 8.5], ['address', 9], ['type', 4.5], ['history', 5.5], ['alarms', 5.5],
];

const NoValue = () => <span className="text-muted-foreground">–</span>;

/** The figure as the state allows: red in alarm, grey when it is not to be trusted. */
const valueTone = (s: TagState) => (s === 'alarm' ? 'text-status-critical' : s === 'ok' ? '' : 'text-muted-foreground');
/** An old value says its age in amber: it is the reason the value is grey. */
const ageTone = (s: TagState) => (s === 'offline' || s === 'stale' ? 'font-medium text-status-warning' : 'text-muted-foreground');

function Age({ row }: { row: TagRowData }) {
    if (!row.value?.timestamp) return <NoValue />;
    return <span title={absoluteTime(row.value.timestamp)} className={ageTone(row.state)}>{timeAgo(row.value.timestamp, i18n.language)}</span>;
}

/** Figures on one edge, units on the next: a column to run down with the eye. */
function Value({ row, ready }: { row: TagRowData; ready: boolean }) {
    if (!ready) return <Skeleton className="ml-auto mr-14 h-4 w-16" />;
    const text = formatTagValue(row.tag, row.value);
    return (
        <span className={cn('flex items-baseline justify-end gap-1.5 whitespace-nowrap', valueTone(row.state))}>
            <span className="truncate text-base font-semibold leading-tight" title={text}>{text}</span>
            <span className="w-12 shrink-0 truncate text-left text-xs text-muted-foreground" title={row.tag.eu_unit}>{row.value ? row.tag.eu_unit : ''}</span>
        </span>
    );
}

function SortHead({ field, sort, onSort, children, className }: {
    field: TagSortField; sort: Props['sort']; onSort: Props['onSort']; children: ReactNode; className?: string;
}) {
    const on = sort.field === field;
    const Icon = !on ? ArrowUpDown : sort.dir === 'asc' ? ArrowUp : ArrowDown;
    return (
        <TableHead className={className} aria-sort={!on ? 'none' : sort.dir === 'asc' ? 'ascending' : 'descending'}>
            <button type="button" onClick={() => onSort(field)} className="group/sort inline-flex h-9 items-center gap-1 hover:text-foreground">
                {children}
                <Icon size={16} aria-hidden className={on ? 'text-foreground' : 'opacity-40 group-hover/sort:opacity-100'} />
            </button>
        </TableHead>
    );
}

/**
 * The tags with their live values: a table on a desk, a list to run with a
 * thumb on a phone or where the open menu leaves the names no room.
 */
export function TagList(props: Props) {
    return (
        <div className="@container">
            <div className="hidden @min-[45rem]:block"><TagTable {...props} /></div>
            <ul className="divide-y @min-[45rem]:hidden">
                {props.rows.map((row) => <PhoneRow key={row.tag.id} {...props} row={row} />)}
            </ul>
        </div>
    );
}

function TagTable({ rows, valuesReady, show, defaultMaxS, selectable, allSelected, onSelectAll, onSelect, sort, onSort, actions, onHistory }: Props) {
    const { t } = useTranslation();
    // With every column on, the table scrolls in its panel rather than squeezing the names out.
    const min = WIDTHS.reduce((sum, [id, w]) => sum + (show(id) ? w : 0), 13 + 2.75 + 5.5);
    return (
        <Table className="table-fixed @min-[68rem]:min-w-(--tags-min) [&_td]:py-1" style={{ '--tags-min': `${min}rem` } as CSSProperties}>
            <TableHeader>
                <TableRow>
                    {selectable && (
                        <TableHead className="w-11">
                            <Checkbox checked={allSelected} onCheckedChange={onSelectAll} aria-label={t('tagsPage.select_all')} />
                        </TableHead>
                    )}
                    <SortHead field="alias" sort={sort} onSort={onSort}>{t('tagsPage.col_tag')}</SortHead>
                    {show('value') && <TableHead className="w-40 pr-[4.125rem] text-right">{t('tagsPage.col_value')}</TableHead>}
                    {show('state') && <TableHead className="w-34">{t('tagsPage.col_state')}</TableHead>}
                    {show('updated') && <TableHead className="w-23">{t('tagsPage.col_updated')}</TableHead>}
                    {show('gateway') && <TableHead className={cn(WIDE, 'w-34 @min-[88rem]:w-[17%]')}>{t('tagsPage.col_gateway')}</TableHead>}
                    {show('address') && <SortHead field="code" sort={sort} onSort={onSort} className={cn(WIDE, 'w-36 @min-[88rem]:w-[17%]')}>{t('tagsPage.col_address')}</SortHead>}
                    {show('type') && <TableHead className={cn(WIDE, 'w-18')}>{t('tagsPage.col_type')}</TableHead>}
                    {show('history') && <TableHead className={cn(WIDE, 'w-22')}>{t('tagsPage.col_history')}</TableHead>}
                    {show('alarms') && <TableHead className={cn(WIDE, 'w-22 text-right')} title={t('tagsPage.stat_configured_hint')}>{t('tagsPage.col_alarms')}</TableHead>}
                    <TableHead className="w-22"><span className="sr-only">{t('common.actions')}</span></TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                {rows.map((row) => {
                    const { tag, name, state } = row;
                    return (
                        <TableRow key={tag.id} data-state={row.selected ? 'selected' : undefined}>
                            {selectable && (
                                <TableCell>
                                    <Checkbox checked={row.selected} onCheckedChange={() => onSelect(tag.id)} aria-label={t('coreTables.tags.select_one', { name })} />
                                </TableCell>
                            )}
                            <TableCell>
                                <div className="truncate font-medium" title={name}>{name}</div>
                                <div className="truncate text-xs text-muted-foreground @min-[68rem]:hidden">
                                    {row.gateway && <>{row.gateway}, </>}<span className="font-mono">{tag.code}</span>
                                </div>
                            </TableCell>
                            {show('value') && <TableCell><Value row={row} ready={valuesReady} /></TableCell>}
                            {show('state') && <TableCell>{valuesReady || state === 'alarm' ? <TagStateBadge state={state} /> : null}</TableCell>}
                            {show('updated') && <TableCell className="truncate text-xs"><Age row={row} /></TableCell>}
                            {show('gateway') && <TableCell className={cn(WIDE, 'truncate text-muted-foreground')} title={row.gateway}>{row.gateway ?? <NoValue />}</TableCell>}
                            {show('address') && <TableCell className={cn(WIDE, 'truncate font-mono text-xs text-muted-foreground')} title={tag.code}>{tag.code}</TableCell>}
                            {show('type') && <TableCell className={cn(WIDE, 'text-xs text-muted-foreground')}>{tag.data_type}</TableCell>}
                            {show('history') && (
                                <TableCell className={cn(WIDE, 'text-muted-foreground')}
                                    title={storageWords(storageOfTag(tag), { data_type: tag.data_type, unit: tag.eu_unit ?? '' }, defaultMaxS, i18n.language, t)}>
                                    {tag.historize ? t('common.yes') : t('common.no')}
                                </TableCell>
                            )}
                            {show('alarms') && <TableCell className={cn(WIDE, 'text-right')}>{row.alarmRules || <NoValue />}</TableCell>}
                            <TableCell>
                                <div className="flex items-center justify-end">
                                    <IconButton size="sm" icon={History} label={t('tagsPage.view_history')} onClick={() => onHistory(row)} />
                                    <RowActions label={name} actions={actions(row)} />
                                </div>
                            </TableCell>
                        </TableRow>
                    );
                })}
            </TableBody>
        </Table>
    );
}

/** Name on the left, the value large on the right; touching either opens its history. */
function PhoneRow({ row, valuesReady, selectable, onSelect, actions, onHistory }: { row: TagRowData } & Props) {
    const { t } = useTranslation();
    const { tag, name, state } = row;
    const quiet = state === 'ok' || (!valuesReady && state !== 'alarm');
    return (
        <li className={cn('flex items-center pl-3 pr-1', row.selected && 'bg-primary/8')}>
            {selectable && (
                <label className="-ml-3 flex min-h-11 shrink-0 items-center pl-3 pr-1">
                    <Checkbox className="size-5" checked={row.selected} onCheckedChange={() => onSelect(tag.id)}
                        aria-label={t('coreTables.tags.select_one', { name })} />
                </label>
            )}
            <button type="button" onClick={() => onHistory(row)} className="grid min-h-16 min-w-0 flex-1 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 px-2 py-2 text-left">
                <span className="min-w-0">
                    <span className="line-clamp-2 font-medium leading-snug wrap-anywhere">{name}</span>
                    <span className="block truncate text-xs text-muted-foreground">{row.gateway ?? tag.code}</span>
                    {!quiet && <span className="mt-1 block"><TagStateBadge state={state} /></span>}
                </span>
                <span className="text-right">
                    {valuesReady ? (
                        <span className={cn('block whitespace-nowrap text-xl font-semibold leading-tight', valueTone(state))}>
                            {formatTagValue(tag, row.value)}
                            {tag.eu_unit && row.value && <span className="ml-1 text-sm font-normal text-muted-foreground">{tag.eu_unit}</span>}
                        </span>
                    ) : <Skeleton className="ml-auto h-6 w-20" />}
                    {row.value && <span className="block text-xs"><Age row={row} /></span>}
                </span>
            </button>
            <RowActions label={name} actions={actions(row)} />
        </li>
    );
}
