import type { CSSProperties, ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, ArrowUpDown, History } from '@/components/icons';
import { Checkbox } from '@/components/ui/checkbox';
import { IconButton } from '@/components/ui/icon-button';
import { Skeleton } from '@/components/ui/skeleton';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { useNow } from '@/hooks/useNow';
import i18n from '@/i18n';
import { QUALITY_BAD, QUALITY_GOOD } from '@/lib/quality';
import { timeAgo } from '@/lib/relativeTime';
import { storageOfTag, storageWords } from '@/lib/storageSettings';
import { cn } from '@/lib/utils';
import type { LiveValue } from '@/hooks/useRealtime';
import type { Tag } from '@/types';
import { TagStateBadge } from './TagStateBadge';
import { absoluteTime, formatDuration, formatTagValue } from './tagValue';

export type TagSort = '' | 'alias' | '-alias' | 'code' | '-code';

export interface TagRowData {
    tag: Tag;
    name: string;
    gateway?: string;
    live?: LiveValue;
    /** Its value has been read: until then it is a skeleton, so rows do not jump. */
    ready: boolean;
    inAlarm: boolean;
    /** The value is held at by hand: to what, by whom, until when. */
    forced?: string;
    /** Alarm conditions set on the tag. */
    alarmRules: number;
    selected: boolean;
}

interface Props {
    rows: TagRowData[];
    show: (column: string) => boolean;
    /** The installation's longest interval between two readings, for the tags without their own. */
    defaultMaxS: number;
    /** Administrators select rows for the bulk actions. */
    selectable: boolean;
    onSelectAll: () => void;
    onSelect: (tag: Tag) => void;
    sort: TagSort;
    onSort: (s: TagSort) => void;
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
    ['value', 10], ['state', 9.5], ['updated', 5.75], ['gateway', 8.5], ['address', 9], ['type', 4.5], ['history', 5.5], ['alarms', 5.5],
];

const NoValue = () => <span className="text-muted-foreground">–</span>;

const isGood = (row: TagRowData) => row.live?.quality === QUALITY_GOOD;
/** The figure as the state allows: red in alarm, grey when it is not to be trusted. */
const valueTone = (row: TagRowData) => (row.inAlarm ? 'text-status-critical' : isGood(row) ? '' : 'text-muted-foreground');

const UNITS = [86_400, 3_600, 60];

/**
 * How old the value is. A bad one has the time it turned bad, not the one of
 * the reading on show: it says for how long. In amber when time is the matter.
 */
function Age({ row, now }: { row: TagRowData; now: number }) {
    const { t } = useTranslation();
    const at = row.live?.timestamp;
    if (!at) return <NoValue />;
    const bad = row.live?.quality === QUALITY_BAD;
    const old = row.live?.reason === 'stale' || row.live?.reason === 'comm_failure';
    const seconds = (now - at) / 1000;
    const unit = UNITS.find((u) => seconds >= u);
    return (
        <span title={bad ? t('tagsPage.last_update', { when: absoluteTime(at) }) : absoluteTime(at)} className={old ? 'font-medium text-status-warning' : 'text-muted-foreground'}>
            {bad && unit ? t('tagsPage.since', { time: formatDuration(Math.floor(seconds / unit) * unit) }) : timeAgo(at, i18n.language, now)}
        </span>
    );
}

/** Figures on one edge, units on the next: a column to run down with the eye. */
function Value({ row }: { row: TagRowData }) {
    if (!row.ready) return <Skeleton className="ml-auto mr-14 h-4 w-16" />;
    const text = formatTagValue(row.tag, row.live?.value);
    return (
        <span className={cn('flex items-baseline justify-end gap-1.5 whitespace-nowrap', valueTone(row))}>
            <span className="truncate text-base font-semibold leading-tight" title={text}>{text}</span>
            <span className="w-12 shrink-0 truncate text-left text-xs text-muted-foreground" title={row.tag.eu_unit}>{row.live?.value != null ? row.tag.eu_unit : ''}</span>
        </span>
    );
}

function SortHead({ field, sort, onSort, children, className }: {
    field: 'alias' | 'code'; sort: Props['sort']; onSort: Props['onSort']; children: ReactNode; className?: string;
}) {
    const on = sort.endsWith(field);
    const down = sort.startsWith('-');
    const Icon = !on ? ArrowUpDown : down ? ArrowDown : ArrowUp;
    // A third touch gives back the order chosen for the tags.
    const next: TagSort = !on ? field : down ? '' : `-${field}`;
    return (
        <TableHead className={className} aria-sort={!on ? 'none' : down ? 'descending' : 'ascending'}>
            <button type="button" onClick={() => onSort(next)} className="group/sort inline-flex h-9 items-center gap-1 hover:text-foreground">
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
    // The ages go on also when nothing arrives any more.
    const now = useNow(15_000);
    return (
        <div className="@container">
            <div className="hidden @min-[45rem]:block"><TagTable {...props} now={now} /></div>
            <ul className="divide-y @min-[45rem]:hidden">
                {props.rows.map((row) => <PhoneRow key={row.tag.id} {...props} row={row} now={now} />)}
            </ul>
        </div>
    );
}

function TagTable({ rows, show, defaultMaxS, selectable, onSelectAll, onSelect, sort, onSort, actions, onHistory, now }: Props & { now: number }) {
    const { t } = useTranslation();
    // With every column on, the table scrolls in its panel rather than squeezing the names out.
    const min = WIDTHS.reduce((sum, [id, w]) => sum + (show(id) ? w : 0), 13 + 2.75 + 5.5);
    return (
        <Table className="table-fixed @min-[68rem]:min-w-(--tags-min) [&_td]:py-1" style={{ '--tags-min': `${min}rem` } as CSSProperties}>
            <TableHeader>
                <TableRow>
                    {selectable && (
                        <TableHead className="w-11">
                            <Checkbox checked={rows.every((r) => r.selected)} onCheckedChange={onSelectAll} aria-label={t('tagsPage.select_all')} />
                        </TableHead>
                    )}
                    <SortHead field="alias" sort={sort} onSort={onSort}>{t('tagsPage.col_tag')}</SortHead>
                    {show('value') && <TableHead className="w-40 pr-[4.125rem] text-right">{t('tagsPage.col_value')}</TableHead>}
                    {show('state') && <TableHead className="w-38">{t('tagsPage.col_state')}</TableHead>}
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
                    const { tag, name } = row;
                    return (
                        <TableRow key={tag.id} data-state={row.selected ? 'selected' : undefined}>
                            {selectable && (
                                <TableCell>
                                    <Checkbox checked={row.selected} onCheckedChange={() => onSelect(tag)} aria-label={t('coreTables.tags.select_one', { name })} />
                                </TableCell>
                            )}
                            <TableCell>
                                <div className="truncate font-medium" title={name}>{name}</div>
                                <Forced row={row} />
                                <div className="truncate text-xs text-muted-foreground @min-[68rem]:hidden">
                                    {row.gateway && <>{row.gateway}, </>}<span className="font-mono">{tag.code}</span>
                                </div>
                            </TableCell>
                            {show('value') && <TableCell><Value row={row} /></TableCell>}
                            {show('state') && <TableCell>{row.ready || row.inAlarm ? <TagStateBadge live={row.live} inAlarm={row.inAlarm} /> : null}</TableCell>}
                            {show('updated') && <TableCell className="truncate text-xs"><Age row={row} now={now} /></TableCell>}
                            {show('gateway') && <TableCell className={cn(WIDE, 'truncate text-muted-foreground')} title={row.gateway}>{row.gateway ?? <NoValue />}</TableCell>}
                            {show('address') && <TableCell className={cn(WIDE, 'truncate font-mono text-xs text-muted-foreground')} title={tag.code}>{tag.code}</TableCell>}
                            {show('type') && <TableCell className={cn(WIDE, 'text-xs text-muted-foreground')}>{tag.data_type}</TableCell>}
                            {show('history') && (
                                <TableCell className={cn(WIDE, 'text-muted-foreground')}
                                    title={storageWords(storageOfTag(tag), { data_type: tag.data_type, unit: tag.eu_unit }, defaultMaxS, i18n.language, t)}>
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

/** Said in the row, not only in the badge: a value that is not the device's must not pass for one. */
function Forced({ row }: { row: TagRowData }) {
    if (!row.forced) return null;
    return (
        <span className="block text-xs font-medium text-status-warning">
            {row.forced}
            {row.tag.forced_reason && <span className="block font-normal text-muted-foreground wrap-anywhere">{row.tag.forced_reason}</span>}
        </span>
    );
}

/** Name on the left, the value large on the right; touching either opens its history. */
function PhoneRow({ row, selectable, onSelect, actions, onHistory, now }: { row: TagRowData; now: number } & Props) {
    const { t } = useTranslation();
    const { tag, name } = row;
    // Nothing to add to the figure, or to the line that says it is forced.
    const quiet = !row.inAlarm && (!row.ready || (isGood(row) && (!row.live?.reason || !!row.forced)));
    return (
        <li className={cn('flex items-center pl-3 pr-1', row.selected && 'bg-primary/8')}>
            {selectable && (
                <label className="-ml-3 flex min-h-11 shrink-0 items-center pl-3 pr-1">
                    <Checkbox className="size-5" checked={row.selected} onCheckedChange={() => onSelect(tag)}
                        aria-label={t('coreTables.tags.select_one', { name })} />
                </label>
            )}
            <button type="button" onClick={() => onHistory(row)} className="grid min-h-16 min-w-0 flex-1 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 px-2 py-2 text-left">
                <span className="min-w-0">
                    <span className="line-clamp-2 font-medium leading-snug wrap-anywhere">{name}</span>
                    <span className="block truncate text-xs text-muted-foreground">{row.gateway ?? tag.code}</span>
                    <Forced row={row} />
                    {!quiet && <span className="mt-1 block"><TagStateBadge live={row.live} inAlarm={row.inAlarm} /></span>}
                </span>
                <span className="text-right">
                    {row.ready ? (
                        <span className={cn('block whitespace-nowrap text-xl font-semibold leading-tight', valueTone(row))}>
                            {formatTagValue(tag, row.live?.value)}
                            {tag.eu_unit && row.live?.value != null && <span className="ml-1 text-sm font-normal text-muted-foreground">{tag.eu_unit}</span>}
                        </span>
                    ) : <Skeleton className="ml-auto h-6 w-20" />}
                    {!!row.live?.timestamp && <span className="block text-xs"><Age row={row} now={now} /></span>}
                </span>
            </button>
            <RowActions label={name} actions={actions(row)} />
        </li>
    );
}
