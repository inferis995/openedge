import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { i3xApi, type I3XAlarm } from '@/api/i3x';
import { Button } from '@/components/ui/button';
import { QueryState } from '@/components/ui/page-state';
import { PriorityLabel } from '@/components/ui/priority-mark';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { alarmTypeBadgeLabel } from '@/lib/alarmTypes';
import { fmtWhen } from '@/lib/mesFormat';
import { severityPriority } from '@/lib/status';
import { Exchange } from './Exchange';
import { BASE } from './format';
import { alarmsQuery, historyQuery, openAlarms } from './queries';

export function AlarmsPane({ writeAllowed }: { writeAllowed: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const active = useQuery(alarmsQuery);
    const history = useQuery(historyQuery);
    const open = openAlarms(active.data?.items ?? []);
    const acked = open.filter((a) => a.status === 'Acknowledged').length;
    const past = history.data?.items ?? [];
    const ack = useMutation({
        mutationFn: (a: I3XAlarm) => i3xApi.acknowledgeAlarm(a.id),
        onSuccess: (_, a) => {
            toast.success(t('i3xPage.alarm_acked', { id: a.id }));
            void qc.invalidateQueries({ queryKey: alarmsQuery.queryKey });
            void qc.invalidateQueries({ queryKey: historyQuery.queryKey });
        },
        onError: () => toast.error(t('i3xPage.ack_error')),
    });
    const name = (a: I3XAlarm) => (
        <div className="min-w-0">
            <p className="break-words font-medium">{a.propertyName || a.propertyId}</p>
            <p className="text-xs text-muted-foreground">{a.equipmentName || a.equipmentId}</p>
        </div>
    );
    const what = (a: I3XAlarm) => (
        <div className="min-w-0">
            <p className="break-words">{a.message}</p>
            <p className="text-xs text-muted-foreground">{alarmTypeBadgeLabel(a.alarmType)}, <span className="font-mono">{a.id}</span></p>
        </div>
    );
    const level = (a: I3XAlarm, on: boolean) => (
        <PriorityLabel level={severityPriority(a.severity)} active={on}>{t(`i3xPage.severity_${a.severity}`, { defaultValue: a.severity })}</PriorityLabel>
    );
    return (
        <div className="space-y-8">
            <Section title={t('i3xPage.active_alarms')} description={acked > 0 ? t('i3xPage.acked_alarms', { count: acked }) : undefined}>
                <QueryState isLoading={active.isLoading} error={active.data ? undefined : active.error} onRetry={() => void active.refetch()}>
                    <div className="overflow-hidden rounded-lg border bg-card">
                        {open.length === 0 ? <p className="p-6 text-center text-sm text-muted-foreground">{t('i3xPage.no_active_alarms')}</p> : (
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('i3xPage.col_severity')}</TableHead>
                                        <TableHead>{t('i3xPage.col_property')}</TableHead>
                                        <TableHead>{t('i3xPage.col_message')}</TableHead>
                                        <TableHead>{t('i3xPage.col_trigger')}</TableHead>
                                        <TableHead>{t('i3xPage.col_status')}</TableHead>
                                        {writeAllowed && <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>}
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {open.map((a) => (
                                        <TableRow key={a.id}>
                                            <TableCell className="align-top">{level(a, a.status === 'Active')}</TableCell>
                                            <TableCell className="align-top">{name(a)}</TableCell>
                                            <TableCell className="align-top">{what(a)}</TableCell>
                                            <TableCell className="align-top whitespace-nowrap">{fmtWhen(a.triggerTime)}</TableCell>
                                            <TableCell className="align-top">
                                                <div>
                                                    <StatusBadge tone={a.status === 'Active' ? 'critical' : 'neutral'}>{t(`i3xPage.status_${a.status}`, { defaultValue: a.status })}</StatusBadge>
                                                    {a.status === 'Acknowledged' && a.ackUser && <p className="text-xs text-muted-foreground">{a.ackUser}</p>}
                                                </div>
                                            </TableCell>
                                            {writeAllowed && (
                                                <TableCell className="text-right align-top">
                                                    {a.status === 'Active' && (
                                                        <Button variant="outline" size="sm" disabled={ack.isPending && ack.variables?.id === a.id} onClick={() => ack.mutate(a)}>{t('i3xPage.ack')}</Button>
                                                    )}
                                                </TableCell>
                                            )}
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        )}
                        {active.data && <Exchange path={`${BASE}/alarms`} answer={active.data} />}
                    </div>
                </QueryState>
            </Section>
            <Section title={t('i3xPage.alarm_history')} description={t('i3xPage.alarm_history_desc')}>
                <QueryState isLoading={history.isLoading} error={history.data ? undefined : history.error} onRetry={() => void history.refetch()}>
                    <div className="overflow-hidden rounded-lg border bg-card">
                        {past.length === 0 ? <p className="p-6 text-center text-sm text-muted-foreground">{t('i3xPage.no_history_events')}</p> : (
                            <div className="sm:max-h-[32rem] sm:overflow-y-auto">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('i3xPage.col_severity')}</TableHead>
                                            <TableHead>{t('i3xPage.col_property')}</TableHead>
                                            <TableHead>{t('i3xPage.col_message')}</TableHead>
                                            <TableHead>{t('i3xPage.col_trigger')}</TableHead>
                                            <TableHead>{t('i3xPage.col_clear')}</TableHead>
                                            <TableHead>{t('i3xPage.col_status')}</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {past.map((a) => (
                                            <TableRow key={a.id}>
                                                <TableCell className="align-top">{level(a, a.status === 'Active')}</TableCell>
                                                <TableCell className="align-top">{name(a)}</TableCell>
                                                <TableCell className="align-top">{what(a)}</TableCell>
                                                <TableCell className="align-top whitespace-nowrap">{fmtWhen(a.triggerTime)}</TableCell>
                                                <TableCell className="align-top whitespace-nowrap">{a.clearTime ? fmtWhen(a.clearTime) : <span className="text-muted-foreground">–</span>}</TableCell>
                                                <TableCell className="align-top">{t(`i3xPage.status_${a.status}`, { defaultValue: a.status })}</TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                        )}
                        {history.data && <Exchange path={`${BASE}/alarms/history?limit=100&offset=0`} answer={history.data} />}
                    </div>
                </QueryState>
            </Section>
        </div>
    );
}
