import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Badge } from '@/components/ui/badge';
import { Skeleton } from '@/components/ui/skeleton';
import { Download, Activity, Users, Calendar, Wifi, WifiOff, LogIn, LogOut } from 'lucide-react';
import { format, startOfDay, endOfDay } from 'date-fns';
import { it as itLocale, enUS } from 'date-fns/locale';
import { useTranslation } from 'react-i18next';
import { useNavigationStore } from '@/stores/useNavigationStore';
import api from '@/api/client';
import { toast } from 'sonner';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';

interface HistoryEvent {
    timestamp: number;
    type: string;
    source: string;
    status: string;
    message: string;
}

interface AuditLog {
    id: number;
    user_id: number | null;
    username: string;
    action: string;
    ip_address: string;
    user_agent: string;
    details: { org_id?: number; role?: string; reason?: string } | null;
    success: boolean;
    created_at: string;
}

type LogType = 'plc' | 'users';

function TableSkeleton({ cols, rows = 6 }: { cols: number; rows?: number }) {
    return (
        <>
            {Array.from({ length: rows }).map((_, i) => (
                <TableRow key={i}>
                    {Array.from({ length: cols }).map((_, j) => (
                        <TableCell key={j}><Skeleton className="h-4 w-full" /></TableCell>
                    ))}
                </TableRow>
            ))}
        </>
    );
}

const HistoryPage = () => {
    const { t, i18n } = useTranslation();
    const dfLocale = i18n.language?.startsWith('it') ? itLocale : enUS;
    const statusLabel = (s: string) => (s === 'online' || s === 'offline' ? t(`historyPage.status_${s}`) : s);
    const actionLabel = (a: string) => (a === 'login' || a === 'logout' ? t(`historyPage.action_${a}`) : a);
    const { selectedOrgId } = useNavigationStore();
    const [date, setDate] = useState<Date | undefined>(new Date());
    const [logType, setLogType] = useState<LogType>('plc');
    const [actionFilter, setActionFilter] = useState<string>('all');

    const { data: events, isLoading: eventsLoading, error: eventsError, refetch: refetchEvents } = useQuery({
        queryKey: ['history', 'events', selectedOrgId, date],
        queryFn: async () => {
            if (!selectedOrgId || !date) return [];
            const start = startOfDay(date).toISOString();
            const end = endOfDay(date).toISOString();
            const response = await api.get<HistoryEvent[]>(`/history/events`, { params: { start, end } });
            return response.data;
        },
        enabled: !!selectedOrgId && !!date,
    });

    const { data: auditLogs, isLoading: auditLoading, error: auditError, refetch: refetchAudit } = useQuery({
        queryKey: ['audit', 'logs', selectedOrgId, date, actionFilter],
        queryFn: async () => {
            if (!selectedOrgId || !date) return [];
            const start = startOfDay(date).toISOString();
            const end = endOfDay(date).toISOString();
            const params: Record<string, string> = { start, end };
            if (actionFilter !== 'all') params.action = actionFilter;
            const response = await api.get<AuditLog[]>(`/audit/logs`, { params });
            return response.data;
        },
        enabled: !!selectedOrgId && !!date,
    });

    const filteredEvents = (() => {
        if (!events) return [];
        const sorted = [...events].sort((a, b) => a.timestamp - b.timestamp);
        const result: HistoryEvent[] = [];
        const lastStatus: Record<string, string> = {};
        for (const event of sorted) {
            if (event.type !== 'connection') { result.push(event); continue; }
            const key = event.source;
            if (lastStatus[key] !== event.status) {
                result.push(event);
                lastStatus[key] = event.status;
            }
        }
        return result.reverse();
    })();

    const exportEventsCSV = () => {
        const rows = filteredEvents.map(e => [
            `"${format(new Date(e.timestamp), 'dd/MM/yyyy HH:mm:ss')}"`,
            `"${e.source}"`,
            `"${e.status}"`,
            `"${e.message || ''}"`,
        ].join(','));
        const csv = [[t('historyPage.col_datetime'), t('historyPage.col_gateway'), t('historyPage.col_status'), t('historyPage.col_message')].join(','), ...rows].join('\n');
        const blob = new Blob([csv], { type: 'text/csv' });
        const a = document.createElement('a');
        a.href = URL.createObjectURL(blob);
        a.download = `plc_events_${date ? format(date, 'yyyyMMdd') : 'export'}.csv`;
        a.click();
        URL.revokeObjectURL(a.href);
        toast.success(t('historyPage.export_done'));
    };

    const exportAuditCSV = () => {
        if (!auditLogs) return;
        const rows = auditLogs.map(l => [
            `"${format(new Date(l.created_at), 'dd/MM/yyyy HH:mm:ss')}"`,
            `"${l.username}"`,
            `"${l.action}"`,
            `"${l.ip_address}"`,
            `"${l.success ? t('historyPage.result_success') : t('historyPage.result_failed')}"`,
        ].join(','));
        const csv = [[t('historyPage.col_datetime'), t('historyPage.col_user'), t('historyPage.col_action'), t('historyPage.col_ip_short'), t('historyPage.col_result')].join(','), ...rows].join('\n');
        const blob = new Blob([csv], { type: 'text/csv' });
        const a = document.createElement('a');
        a.href = URL.createObjectURL(blob);
        a.download = `audit_${date ? format(date, 'yyyyMMdd') : 'export'}.csv`;
        a.click();
        URL.revokeObjectURL(a.href);
        toast.success(t('historyPage.export_done'));
    };

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('historyPage.title')}
                description={t('historyPage.subtitle')}
                actions={<>
                <div className="relative">
                    <Calendar className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground z-10 pointer-events-none" />
                    <input
                        type="date"
                        className="flex h-10 w-full pl-10 pr-3 rounded-md border border-input bg-card text-foreground text-sm focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-primary"
                        value={date ? format(date, 'yyyy-MM-dd') : ''}
                        // "yyyy-MM-dd" alone parses as UTC midnight: west of
                        // Greenwich that is the day before. With a time it is local.
                        onChange={e => setDate(e.target.value ? new Date(`${e.target.value}T00:00:00`) : undefined)}
                        aria-label={t('historyPage.pick_day')}
                    />
                </div>
                </>}
            />

            {/* Tab Buttons */}
            <div className="flex gap-2">
                <Button variant={logType === 'plc' ? 'default' : 'outline'} onClick={() => setLogType('plc')} className="gap-2">
                    <Activity className="h-4 w-4" /> {t('historyPage.tab_plc')}
                    {filteredEvents.length > 0 && logType === 'plc' && (
                        <Badge variant="secondary" className="ml-1">{filteredEvents.length}</Badge>
                    )}
                </Button>
                <Button variant={logType === 'users' ? 'default' : 'outline'} onClick={() => setLogType('users')} className="gap-2">
                    <Users className="h-4 w-4" /> {t('historyPage.tab_users')}
                    {auditLogs && auditLogs.length > 0 && logType === 'users' && (
                        <Badge variant="secondary" className="ml-1">{auditLogs.length}</Badge>
                    )}
                </Button>
            </div>

            {logType === 'plc' && eventsError && (
                <ErrorState error={eventsError} onRetry={() => void refetchEvents()} />
            )}
            {/* PLC Events */}
            {logType === 'plc' && !eventsError && (
                <Card>
                    <CardHeader className="border-b pb-4">
                        <div className="flex items-center justify-between">
                            <div>
                                <CardTitle>{t('historyPage.plc_title')}</CardTitle>
                                <CardDescription>{t('historyPage.plc_desc')}</CardDescription>
                            </div>
                            <Button variant="outline" size="sm" className="gap-2" onClick={exportEventsCSV}
                                disabled={filteredEvents.length === 0}>
                                <Download className="h-4 w-4" /> {t('historyPage.export_csv')}
                            </Button>
                        </div>
                    </CardHeader>
                    <CardContent className="pt-4 p-0">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('historyPage.col_datetime')}</TableHead>
                                    <TableHead>{t('historyPage.col_gateway')}</TableHead>
                                    <TableHead>{t('historyPage.col_status')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {eventsLoading ? (
                                    <TableSkeleton cols={3} />
                                ) : filteredEvents.length === 0 ? (
                                    <TableRow>
                                        <TableCell colSpan={3} className="text-center py-12">
                                            <div className="flex flex-col items-center gap-2 text-muted-foreground">
                                                <Activity className="w-10 sm:w-8 h-10 sm:h-8 opacity-30" />
                                                <p className="font-medium">{t('historyPage.plc_empty')}</p>
                                                <p className="text-xs">{t('historyPage.for_selected_day')}</p>
                                            </div>
                                        </TableCell>
                                    </TableRow>
                                ) : filteredEvents.map((event, i) => (
                                    <TableRow key={i}>
                                        <TableCell className="font-medium whitespace-nowrap">
                                            {format(new Date(event.timestamp), 'HH:mm:ss')}
                                            <span className="text-xs text-muted-foreground ml-2">
                                                {format(new Date(event.timestamp), 'dd MMM', { locale: dfLocale })}
                                            </span>
                                        </TableCell>
                                        <TableCell className="font-mono text-sm">{event.source}</TableCell>
                                        <TableCell>
                                            <div className="flex items-center gap-2">
                                                {event.status === 'online'
                                                    ? <Wifi className="w-4 h-4 text-status-good" aria-hidden />
                                                    : <WifiOff className="w-4 h-4 text-status-critical" aria-hidden />}
                                                <StatusBadge tone={event.status === 'online' ? 'good' : event.status === 'offline' ? 'critical' : 'neutral'}>
                                                    {statusLabel(event.status)}
                                                </StatusBadge>
                                            </div>
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </CardContent>
                </Card>
            )}

            {logType === 'users' && auditError && (
                <ErrorState error={auditError} onRetry={() => void refetchAudit()} />
            )}
            {/* User Activity */}
            {logType === 'users' && !auditError && (
                <Card>
                    <CardHeader className="border-b pb-4">
                        <div className="flex items-center justify-between flex-wrap gap-3">
                            <div>
                                <CardTitle>{t('historyPage.users_title')}</CardTitle>
                                <CardDescription>{t('historyPage.users_desc')}</CardDescription>
                            </div>
                            <div className="flex items-center gap-2">
                                <Select value={actionFilter} onValueChange={setActionFilter}>
                                    <SelectTrigger className="w-[150px]">
                                        <SelectValue placeholder={t('historyPage.filter')} />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="all">{t('historyPage.all_actions')}</SelectItem>
                                        <SelectItem value="login">{t('historyPage.action_login')}</SelectItem>
                                        <SelectItem value="logout">{t('historyPage.action_logout')}</SelectItem>
                                    </SelectContent>
                                </Select>
                                <Button variant="outline" size="sm" className="gap-2" onClick={exportAuditCSV}
                                    disabled={!auditLogs || auditLogs.length === 0}>
                                    <Download className="h-4 w-4" /> {t('historyPage.export_csv')}
                                </Button>
                            </div>
                        </div>
                    </CardHeader>
                    <CardContent className="p-0">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('historyPage.col_datetime')}</TableHead>
                                    <TableHead>{t('historyPage.col_user')}</TableHead>
                                    <TableHead>{t('historyPage.col_action')}</TableHead>
                                    <TableHead>{t('historyPage.col_ip')}</TableHead>
                                    <TableHead>{t('historyPage.col_result')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {auditLoading ? (
                                    <TableSkeleton cols={5} />
                                ) : !auditLogs || auditLogs.length === 0 ? (
                                    <TableRow>
                                        <TableCell colSpan={5} className="text-center py-12">
                                            <div className="flex flex-col items-center gap-2 text-muted-foreground">
                                                <Users className="w-10 sm:w-8 h-10 sm:h-8 opacity-30" />
                                                <p className="font-medium">{t('historyPage.users_empty')}</p>
                                                <p className="text-xs">{t('historyPage.for_selected_day')}</p>
                                            </div>
                                        </TableCell>
                                    </TableRow>
                                ) : auditLogs.map(log => (
                                    <TableRow key={log.id}>
                                        <TableCell className="font-medium whitespace-nowrap">
                                            {format(new Date(log.created_at), 'HH:mm:ss')}
                                            <span className="text-xs text-muted-foreground ml-2">
                                                {format(new Date(log.created_at), 'dd MMM', { locale: dfLocale })}
                                            </span>
                                        </TableCell>
                                        <TableCell className="font-medium">{log.username}</TableCell>
                                        <TableCell>
                                            <div className="flex items-center gap-1.5">
                                                {log.action === 'login'
                                                    ? <LogIn className="w-3.5 h-3.5 text-status-good" aria-hidden />
                                                    : <LogOut className="w-3.5 h-3.5 text-muted-foreground" />}
                                                <Badge variant={log.action === 'login' ? 'default' : 'secondary'}>
                                                    {actionLabel(log.action)}
                                                </Badge>
                                            </div>
                                        </TableCell>
                                        <TableCell className="font-mono text-sm text-muted-foreground">
                                            {log.ip_address}
                                        </TableCell>
                                        <TableCell>
                                            <StatusBadge tone={log.success ? 'good' : 'critical'}>
                                                {log.success ? t('historyPage.result_success') : t('historyPage.result_failed')}
                                            </StatusBadge>
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </CardContent>
                </Card>
            )}
        </div>
    );
};

export default HistoryPage;
