import { useState, useEffect, useMemo } from 'react';
import { Card, CardContent, CardHeader } from '@/components/ui/card';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Skeleton } from '@/components/ui/skeleton';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { AlertTriangle, BarChart3, BellOff, Info, RefreshCw, Search, Download, Trash2, Siren } from 'lucide-react';
import { useNavigate } from 'react-router-dom';
import type { AxiosError } from 'axios';
import AlarmConsole from '@/components/alarms/AlarmConsole';
import { alarmsApi, AlarmEvent } from '@/api/alarms';
import { tagsApi } from '@/api/tags';
import { Tag } from '@/types';
import { toast } from 'sonner';
import { alarmTypeBadgeLabel } from '@/lib/alarmTypes';
import { SeverityBadge, AlarmStatusBadge } from '@/components/alarms/SeverityBadge';
import { formatLiveValue } from '@/lib/format';
import { useAuthStore } from '@/stores/useAuthStore';
import { useTranslation } from 'react-i18next';
import { startLoad } from '@/lib/startLoad';
import { MobileAlarmList } from '@/components/alarms/MobileAlarmList';
import { Link } from 'react-router-dom';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState } from '@/components/ui/page-state';

function TableSkeletonRows({ cols, rows = 6 }: { cols: number; rows?: number }) {
    return (
        <>
            {Array.from({ length: rows }).map((_, i) => (
                <TableRow key={i}>
                    {Array.from({ length: cols }).map((_, j) => (
                        <TableCell key={j}>
                            <Skeleton className="h-4 w-full" />
                        </TableCell>
                    ))}
                </TableRow>
            ))}
        </>
    );
}

export default function AlarmsPage() {
    const { t: tr, i18n } = useTranslation();
    const { isAdmin } = useAuthStore();
    const navigate = useNavigate();
    const [activeAlarms, setActiveAlarms] = useState<AlarmEvent[]>([]);
    const [history, setHistory] = useState<AlarmEvent[]>([]);
    const [tagsMap, setTagsMap] = useState<Record<number, Tag>>({});
    const [isLoading, setIsLoading] = useState(true);
    // The last load's failure, shown with a retry until a load succeeds.
    const [loadError, setLoadError] = useState<unknown>(null);

    // Confirm dialogs
    const [confirmDelete, setConfirmDelete] = useState<number | null>(null);
    const [confirmClear, setConfirmClear] = useState(false);

    // Search and filter state
    const [searchQuery, setSearchQuery] = useState('');
    const [dateFrom, setDateFrom] = useState('');
    const [dateTo, setDateTo] = useState('');

    // Fetch without flipping the loading flag first: on mount it is already true.
    const fetchData = async () => {
        try {
            const tags = await tagsApi.getAllTags();
            const tMap: Record<number, Tag> = {};
            tags.forEach(t => tMap[t.id] = t);
            setTagsMap(tMap);

            const [active, hist] = await Promise.all([
                alarmsApi.getActiveAlarms(),
                alarmsApi.getAlarmHistory(500),
            ]);
            // One row per open alarm: the backend guarantees a single open
            // row per tag+definition now, but rows written before that fix
            // (or while a restart raced) can still double up. Collapse by
            // tag+definition, latest first — the same picture the I3X page
            // shows, so the two counts can never disagree again.
            const seen = new Set<string>();
            const deduped: AlarmEvent[] = [];
            for (const e of [...(active || [])].sort((a, b) =>
                new Date(b.trigger_time).getTime() - new Date(a.trigger_time).getTime())) {
                const k = `${e.tag_id}|${e.definition_id}`;
                if (seen.has(k)) continue;
                seen.add(k);
                deduped.push(e);
            }
            setActiveAlarms(deduped);
            setHistory(hist || []);
            setLoadError(null);
        } catch (e) {
            setLoadError(e);
        } finally {
            setIsLoading(false);
        }
    };

    const loadData = () => {
        setIsLoading(true);
        return fetchData();
    };

    useEffect(() => {
        startLoad(fetchData);
        const interval = setInterval(loadData, 30000);
        return () => clearInterval(interval);
        // eslint-disable-next-line react-hooks/exhaustive-deps -- mount-once load + poller; fetchers are recreated per render by design
    }, []);

    const filteredHistory = useMemo(() => {
        let filtered = history;
        if (searchQuery.trim()) {
            const q = searchQuery.toLowerCase();
            filtered = filtered.filter(event => {
                const tag = tagsMap[event.tag_id];
                const tagName = event.tag_name || (tag ? (tag.alias || tag.code) : '');
                return tagName.toLowerCase().includes(q) ||
                    (event.message || '').toLowerCase().includes(q) ||
                    (event.alarm_type || '').toLowerCase().includes(q) ||
                    (event.severity || '').toLowerCase().includes(q);
            });
        }
        if (dateFrom) {
            const from = new Date(dateFrom);
            filtered = filtered.filter(e => new Date(e.trigger_time) >= from);
        }
        if (dateTo) {
            const to = new Date(dateTo + 'T23:59:59');
            filtered = filtered.filter(e => new Date(e.trigger_time) <= to);
        }
        return filtered;
    }, [history, searchQuery, dateFrom, dateTo, tagsMap]);

    // The quick acknowledgement of the phone cards. An alarm that needs a
    // comment opens its page, where the comment is asked for.
    const handleAcknowledge = async (id: number) => {
        try {
            await alarmsApi.acknowledgeAlarm(id);
            toast.success(tr('alarmsPage.ack_ok'));
            loadData();
        } catch (e) {
            const data = (e as AxiosError<{ error?: string; code?: string }>).response?.data;
            if (data?.code === 'comment_required') {
                toast.error(tr('alarmwf.code.comment_required'));
                navigate(`/alarms/${id}`);
                return;
            }
            toast.error(data?.error || tr('alarmsPage.ack_failed'));
        }
    };

    const handleDeleteHistory = async (id: number) => {
        try {
            await alarmsApi.deleteAlarmHistory(id);
            toast.success(tr('alarmsPage.event_deleted'));
            loadData();
        } catch {
            toast.error(tr('alarmsPage.delete_failed'));
        }
    };

    const handleClearAllHistory = async () => {
        try {
            await alarmsApi.deleteAllAlarmHistory();
            toast.success(tr('alarmsPage.history_cleared'));
            loadData();
        } catch {
            toast.error(tr('alarmsPage.clear_failed'));
        }
    };

    const handleExportCSV = () => {
        try {
            const headers = [
                tr('alarmsPage.col_status'), tr('alarmsPage.col_severity'), 'Tag', tr('alarmsPage.col_type'),
                tr('alarmsPage.col_message'), tr('alarmsPage.col_value'), tr('alarmsPage.csv_trigger'), tr('alarmsPage.csv_clear'),
                tr('alarmsPage.col_ack_by'), tr('alarmsPage.csv_ack_time'),
            ];
            const rows = filteredHistory.map(e => {
                const tag = tagsMap[e.tag_id];
                const tagName = tag ? (tag.alias || tag.code) : `ID: ${e.tag_id}`;
                return [
                    `"${e.status}"`, `"${e.severity}"`, `"${tagName}"`, `"${e.alarm_type}"`,
                    `"${(e.message || '').replace(/"/g, '""')}"`,
                    `"${e.value_at_trigger?.toFixed(2) ?? ''}"`,
                    `"${formatTime(e.trigger_time)}"`, `"${formatTime(e.clear_time)}"`,
                    `"${e.bg_ack_user || ''}"`, `"${formatTime(e.ack_time)}"`,
                ].join(',');
            });
            const csvContent = 'data:text/csv;charset=utf-8,﻿' + [headers.join(','), ...rows].join('\n');
            const link = document.createElement('a');
            link.setAttribute('href', encodeURI(csvContent));
            link.setAttribute('download', `${tr('alarmsPage.csv_filename')}_${new Date().toISOString().split('T')[0]}.csv`);
            document.body.appendChild(link);
            link.click();
            document.body.removeChild(link);
            toast.success(tr('alarmsPage.csv_ok'));
        } catch {
            toast.error(tr('alarmsPage.csv_failed'));
        }
    };

    const formatTime = (ts: string | null) => {
        if (!ts) return '-';
        return new Date(ts).toLocaleString(i18n.language);
    };


    // Tag and what happened, on two lines: the type and message under the name.
    const TagCell = ({ event, tagName }: { event: AlarmEvent; tagName: string }) => (
        <div className="min-w-0">
            <Link to={`/alarms/${event.id}`} className="block truncate font-medium hover:underline">{tagName}</Link>
            <div className="truncate text-xs text-muted-foreground" title={event.message}>
                {event.alarm_type ? <>{alarmTypeBadgeLabel(event.alarm_type)} · </> : null}{event.message}
            </div>
        </div>
    );

    const renderHistoryTable = () => (
        <Table className="table-fixed min-w-[760px]">
            <TableHeader>
                <TableRow>
                    <TableHead className="w-[110px]">{tr('alarmsPage.col_severity')}</TableHead>
                    <TableHead>Tag</TableHead>
                    <TableHead className="w-[90px] text-right">{tr('alarmsPage.col_value')}</TableHead>
                    <TableHead className="w-[170px]">{tr('alarmsPage.col_trigger_time')}</TableHead>
                    <TableHead className="hidden xl:table-cell w-[170px]">{tr('alarmsPage.col_clear_time')}</TableHead>
                    <TableHead className="hidden lg:table-cell w-[150px]">{tr('alarmsPage.col_ack_by')}</TableHead>
                    <TableHead className="w-[120px]">{tr('alarmsPage.col_status')}</TableHead>
                    {isAdmin() && <TableHead className="w-[56px] text-right"><span className="sr-only">{tr('common.actions')}</span></TableHead>}
                </TableRow>
            </TableHeader>
            <TableBody>
                {isLoading ? (
                    <TableSkeletonRows cols={isAdmin() ? 10 : 9} />
                ) : filteredHistory.length === 0 ? (
                    <TableRow>
                        <TableCell colSpan={10} className="text-center py-12">
                            <div className="flex flex-col items-center gap-2 text-muted-foreground">
                                <Info className="w-10 sm:w-8 h-10 sm:h-8 opacity-30" />
                                <p className="font-medium">{tr('alarmsPage.no_history')}</p>
                                {(searchQuery || dateFrom || dateTo) && (
                                    <p className="text-xs">{tr('alarmsPage.no_history_filtered')}</p>
                                )}
                            </div>
                        </TableCell>
                    </TableRow>
                ) : filteredHistory.map((event, idx) => {
                    const tag = tagsMap[event.tag_id];
                    const tagName = tag ? (tag.alias || tag.code) : `ID: ${event.tag_id}`;
                    return (
                        <TableRow key={`${event.id}-${idx}`}>
                            <TableCell><SeverityBadge severity={event.severity} /></TableCell>
                            <TableCell className="max-w-0"><TagCell event={event} tagName={tagName} /></TableCell>
                            <TableCell className="text-right font-semibold tabular-nums">{event.value_at_trigger != null ? formatLiveValue(event.value_at_trigger, 2) : '—'}</TableCell>
                            <TableCell className="text-sm tabular-nums">{formatTime(event.trigger_time)}</TableCell>
                            <TableCell className="hidden xl:table-cell text-sm tabular-nums">{formatTime(event.clear_time)}</TableCell>
                            <TableCell className="hidden lg:table-cell">
                                <div className="text-xs">
                                    {event.bg_ack_user || '—'}
                                    {event.bg_ack_user && <div className="text-muted-foreground">{formatTime(event.ack_time)}</div>}
                                </div>
                            </TableCell>
                            <TableCell><AlarmStatusBadge status={event.status} /></TableCell>
                            {isAdmin() && (
                                <TableCell className="text-right">
                                    <Button
                                        size="icon" variant="ghost"
                                        onClick={() => setConfirmDelete(event.id)}
                                        className="size-8 text-muted-foreground hover:text-destructive hover:bg-destructive/10"
                                        title={tr('common.delete')}
                                        aria-label={tr('common.delete')}
                                    >
                                        <Trash2 size={14} />
                                    </Button>
                                </TableCell>
                            )}
                        </TableRow>
                    );
                })}
            </TableBody>
        </Table>
    );

    return (
        <div className="h-full flex flex-col overflow-hidden">
            {/* Confirm dialogs */}
            <ConfirmDialog
                open={confirmDelete !== null}
                title={tr('alarmsPage.delete_title')}
                description={tr('alarmsPage.delete_desc')}
                confirmLabel={tr('common.delete')}
                destructive
                onConfirm={() => confirmDelete !== null && handleDeleteHistory(confirmDelete)}
                onCancel={() => setConfirmDelete(null)}
            />
            <ConfirmDialog
                open={confirmClear}
                title={tr('alarmsPage.clear_title')}
                description={tr('alarmsPage.clear_desc')}
                confirmLabel={tr('alarmsPage.clear_confirm')}
                destructive
                onConfirm={handleClearAllHistory}
                onCancel={() => setConfirmClear(false)}
            />
            <PageHeader
                title={tr('alarmsPage.title')}
                description={tr('alarmsPage.subtitle')}
                actions={<>
                <div className="flex items-center gap-2">
                    <Button variant="outline" size="sm" asChild className="gap-1.5">
                        <Link to="/alarm-kpis"><BarChart3 size={14} /> {tr('alarmwf.kpi_link')}</Link>
                    </Button>
                    <Button variant="outline" size="sm" asChild className="gap-1.5">
                        <Link to="/alarm-escalation"><Siren size={14} /> {tr('alarmwf.escalation_link')}</Link>
                    </Button>
                    <Button variant="outline" size="icon" onClick={loadData} disabled={isLoading} title={tr('alarmsPage.refresh')} aria-label={tr('alarmsPage.refresh')}>
                        <RefreshCw className={`h-4 w-4 ${isLoading ? 'animate-spin' : ''}`} />
                    </Button>
                </div>
                </>}
            />

            {loadError != null && !isLoading && (
                <ErrorState className="mb-4 py-6" title={tr('alarmsPage.load_failed')} error={loadError} onRetry={() => void loadData()} />
            )}
            <Card className="flex-1 overflow-hidden flex flex-col">
                <Tabs defaultValue="active" className="h-full flex flex-col">
                    <CardHeader className="pb-3 flex flex-row items-center justify-between space-y-0 shrink-0">
                        <TabsList className="bg-muted w-full sm:w-auto">
                            <TabsTrigger value="active" className="flex-1 sm:flex-none gap-2 px-3 sm:px-6">
                                <AlertTriangle size={16} className="text-status-critical" aria-hidden />
                                {tr('alarmsPage.tab_active')}
                                {activeAlarms.length > 0 && (
                                    <Badge variant="destructive" className="ml-1 px-1.5 py-0 h-5 text-xs rounded-full">
                                        {activeAlarms.length}
                                    </Badge>
                                )}
                            </TabsTrigger>
                            <TabsTrigger value="history" className="flex-1 sm:flex-none gap-2 px-3 sm:px-6">
                                <Info size={16} />
                                {tr('alarmsPage.tab_history')}
                                {history.length > 0 && (
                                    <Badge variant="secondary" className="ml-1 px-1.5 py-0 h-5 text-xs rounded-full">
                                        {history.length}
                                    </Badge>
                                )}
                            </TabsTrigger>
                        </TabsList>
                    </CardHeader>

                    <CardContent className="flex-1 overflow-auto p-0">
                        {/* Active tab */}
                        <TabsContent value="active" className="mt-0 flex flex-col h-full">
                            {/* Phones: cards with a quick acknowledgement; from md: the console. */}
                            <div className="md:hidden">
                                <MobileAlarmList events={activeAlarms} tagsMap={tagsMap} loading={isLoading} onAck={handleAcknowledge}
                                    empty={<div className="flex flex-col items-center gap-2 text-muted-foreground">
                                        <BellOff className="w-10 h-10 opacity-30" />
                                        <p className="font-medium">{tr('alarmsPage.no_active')}</p>
                                        <p className="text-xs">{tr('alarmsPage.no_active_desc')}</p>
                                    </div>} />
                            </div>
                            <div className="hidden md:flex md:flex-col h-full"><AlarmConsole /></div>
                        </TabsContent>

                        {/* History tab */}
                        <TabsContent value="history" className="mt-0">
                            <div className="flex items-center gap-3 p-4 border-b bg-muted/30 flex-wrap">
                                <div className="relative flex-1 min-w-[200px] max-w-sm">
                                    <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                                    <Input
                                        placeholder={tr('alarmsPage.search_placeholder')}
                                        value={searchQuery}
                                        onChange={e => setSearchQuery(e.target.value)}
                                        className="pl-9 h-9"
                                    />
                                </div>
                                <div className="flex items-center gap-2 text-sm text-muted-foreground flex-wrap">
                                    <span>{tr('alarmsPage.date_from')}</span>
                                    <Input type="date" value={dateFrom} onChange={e => setDateFrom(e.target.value)} className="h-9 w-40" />
                                    <span>{tr('alarmsPage.date_to')}</span>
                                    <Input type="date" value={dateTo} onChange={e => setDateTo(e.target.value)} className="h-9 w-40" />
                                    {(searchQuery || dateFrom || dateTo) && (
                                        <Button variant="ghost" size="sm" className="h-9 px-2"
                                            onClick={() => { setSearchQuery(''); setDateFrom(''); setDateTo(''); }}>
                                            {tr('alarmsPage.reset_filters')}
                                        </Button>
                                    )}
                                </div>
                                <div className="flex items-center gap-2 ml-auto">
                                    <span className="text-xs text-muted-foreground">{tr('alarmsPage.results', { count: filteredHistory.length })}</span>
                                    <Button variant="outline" size="sm" className="h-9 gap-2"
                                        onClick={handleExportCSV} disabled={filteredHistory.length === 0}>
                                        <Download size={16} /> {tr('alarmsPage.download_csv')}
                                    </Button>
                                    {isAdmin() && (
                                        <Button variant="outline" size="sm"
                                            className="h-9 gap-2 text-destructive hover:text-destructive hover:bg-destructive/10"
                                            onClick={() => setConfirmClear(true)} disabled={history.length === 0}>
                                            <Trash2 size={16} /> {tr('alarmsPage.delete_all')}
                                        </Button>
                                    )}
                                </div>
                            </div>
                            <div className="md:hidden">
                                <MobileAlarmList events={filteredHistory} tagsMap={tagsMap} loading={isLoading}
                                    empty={<p className="text-center text-sm text-muted-foreground">{tr('alarmsPage.no_history')}</p>} />
                            </div>
                            <div className="hidden md:block">{renderHistoryTable()}</div>
                        </TabsContent>
                    </CardContent>
                </Tabs>
            </Card>
        </div>
    );
}
