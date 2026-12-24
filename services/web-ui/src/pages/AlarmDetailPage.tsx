import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { AxiosError, isAxiosError } from 'axios';
import { CheckCircle2, Loader2 } from '@/components/icons';
import { alarmsApi } from '@/api/alarms';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { AlarmTrendLink } from '@/components/alarms/AlarmTrendLink';
import { AlarmStatusBadge, SeverityBadge } from '@/components/alarms/SeverityBadge';
import { FavoriteStar } from '@/components/mobile/FavoriteStar';
import { alarmTypeBadgeLabel } from '@/lib/alarmTypes';
import { formatLiveValue } from '@/lib/format';
import { timeAgo } from '@/lib/relativeTime';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { ConnectionBanner } from '@/components/verticals/kit';
import { IncidentFromAlarmButton } from '@/components/incidents/FromAlarmButton';

const MAX_COMMENT = 500;

/**
 * One alarm: what, where, when, and the acknowledgement with a comment. It is
 * where a tap on a push notification lands (/alarms/:id), so it works on a
 * phone first.
 */
export default function AlarmDetailPage() {
    const { id } = useParams();
    const alarmId = Number(id);
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [comment, setComment] = useState('');
    const online = useOnlineStatus();
    const { data: alarm, isLoading, error, refetch, dataUpdatedAt } = useQuery({
        queryKey: ['alarm', alarmId],
        queryFn: () => alarmsApi.getAlarm(alarmId),
        enabled: Number.isInteger(alarmId) && alarmId > 0,
        refetchInterval: 30_000,
    });
    const ack = useMutation({
        mutationFn: () => alarmsApi.acknowledgeAlarm(alarmId, comment.trim() || undefined),
        onSuccess: () => {
            toast.success(t('alarmsPage.ack_ok'));
            setComment('');
            void qc.invalidateQueries({ queryKey: ['alarm', alarmId] });
            void qc.invalidateQueries({ queryKey: ['alarms-active-count'] });
        },
        onError: (e) => {
            const data = (e as AxiosError<{ error?: string; code?: string }>).response?.data;
            toast.error(data?.code === 'comment_required'
                ? t('alarmwf.code.comment_required')
                : data?.error || t('alarmsPage.ack_failed'));
        },
    });

    const crumbs = [{ label: t('nav.alarms'), to: '/alarms' }];
    if (isLoading) {
        return <div className="mx-auto max-w-2xl"><PageSkeleton variant="form" rows={4} /></div>;
    }
    // Gone (or never this organization's): say so. Anything else failed to
    // load: say that, with a retry.
    const failed = isAxiosError(error) && (!error.response || error.response.status >= 500);
    if (failed) {
        return (
            <div className="mx-auto max-w-2xl space-y-4">
                <PageHeader breadcrumbs={crumbs} title={t('coreTables.alarm.title_n', { id: alarmId })} />
                <ConnectionBanner errors={error ? [error] : []} />
                <ErrorState title={t('coreTables.alarm.load_error')} error={error} onRetry={() => void refetch()} />
            </div>
        );
    }
    if (!alarm) {
        return (
            <div className="mx-auto max-w-2xl space-y-4">
                <PageHeader breadcrumbs={crumbs} title={t('coreTables.alarm.title_n', { id: alarmId })} />
                <EmptyState icon={CheckCircle2} title={t('mobile.alarm.not_found')} description={t('mobile.alarm.not_found_desc')}
                    action={<Button variant="outline" asChild><Link to="/alarms">{t('mobile.alarm.back')}</Link></Button>} />
            </div>
        );
    }
    const fmt = (ts?: string | null) => (ts ? new Date(ts).toLocaleString(i18n.language) : '—');
    // With the alarm workflow an alarm back to normal waits for its
    // acknowledgement too (RTNUN).
    const ackable = alarm.state
        ? alarm.state === 'UNACK' || alarm.state === 'RTNUN' || alarm.state === 'SHLVD' || alarm.state === 'DSUPR'
            ? !alarm.ack_time : false
        : alarm.status === 'ACTIVE' && !alarm.ack_time && !alarm.clear_time;
    const commentRequired = !!alarm.comment_required;
    const value = alarm.value_at_trigger != null
        ? `${formatLiveValue(alarm.value_at_trigger, 2)}${alarm.unit ? ' ' + alarm.unit : ''}` : '—';

    return (
        <div className="mx-auto max-w-2xl space-y-4">
            <PageHeader
                breadcrumbs={crumbs}
                title={<span className="break-words">{alarm.tag_name}</span>}
                description={alarm.message || undefined}
                actions={(
                    <div className="flex flex-wrap items-center gap-2">
                        <AlarmTrendLink tagId={alarm.tag_id} from={alarm.trigger_time} to={alarm.clear_time} />
                        <IncidentFromAlarmButton alarmId={alarmId} />
                        <FavoriteStar tagId={alarm.tag_id} />
                    </div>
                )}
            >
                <div className="flex flex-wrap items-center gap-2 pt-1">
                    <SeverityBadge severity={alarm.severity} />
                    <AlarmStatusBadge status={alarm.status} />
                    {alarm.alarm_type && <span className="text-xs text-muted-foreground">{alarmTypeBadgeLabel(alarm.alarm_type)}</span>}
                </div>
            </PageHeader>
            <ConnectionBanner errors={error ? [error] : []} lastUpdate={dataUpdatedAt || undefined} />
            <Card>
                <CardHeader className="pb-3">
                    <CardTitle className="text-sm font-semibold text-muted-foreground">{t('coreTables.alarm.details')}</CardTitle>
                </CardHeader>
                <CardContent>
                    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
                        <dt className="text-muted-foreground">{t('mobile.alarm.value')}</dt>
                        <dd className="font-mono text-base font-semibold">{value}</dd>
                        <dt className="text-muted-foreground">{t('mobile.alarm.raised')}</dt>
                        <dd>{fmt(alarm.trigger_time)} <span className="text-muted-foreground">({timeAgo(Date.parse(alarm.trigger_time), i18n.language)})</span></dd>
                        {alarm.clear_time && <><dt className="text-muted-foreground">{t('mobile.alarm.cleared')}</dt><dd>{fmt(alarm.clear_time)}</dd></>}
                        <dt className="text-muted-foreground">{t('mobile.alarm.where')}</dt>
                        <dd className="break-words">{[alarm.site_name, alarm.area_name, alarm.gateway_name].filter(Boolean).join(' › ')}</dd>
                        <dt className="text-muted-foreground">{t('mobile.alarm.address')}</dt>
                        <dd className="break-all font-mono text-xs">{alarm.tag_code}</dd>
                        {alarm.ack_time && (
                            <>
                                <dt className="text-muted-foreground">{t('mobile.alarm.acked_by')}</dt>
                                <dd>{alarm.bg_ack_user} · {fmt(alarm.ack_time)}</dd>
                                {alarm.ack_comment && (
                                    <>
                                        <dt className="text-muted-foreground">{t('mobile.alarm.comment')}</dt>
                                        <dd className="whitespace-pre-wrap break-words">{alarm.ack_comment}</dd>
                                    </>
                                )}
                            </>
                        )}
                    </dl>
                </CardContent>
            </Card>
            {ackable && (
                <Card>
                    <CardContent className="space-y-3 pt-6">
                        <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); ack.mutate(); }}>
                            <Label htmlFor="ack-comment">{commentRequired ? t('mobile.alarm.comment_label_required') : t('mobile.alarm.comment_label')}</Label>
                            <Textarea id="ack-comment" value={comment} maxLength={MAX_COMMENT} rows={3}
                                onChange={(e) => setComment(e.target.value)} placeholder={t('mobile.alarm.comment_placeholder')}
                                className="text-base md:text-sm" aria-describedby="ack-comment-count" />
                            <p id="ack-comment-count" className="text-right text-xs text-muted-foreground">{comment.length}/{MAX_COMMENT}</p>
                            <Button type="submit" className="min-h-12 w-full text-base" disabled={!online || ack.isPending || (commentRequired && !comment.trim())}>
                                {ack.isPending ? <Loader2 className="size-4 animate-spin" /> : <CheckCircle2 className="size-5" aria-hidden />}
                                {t('alarmsPage.ack')}
                            </Button>
                        </form>
                    </CardContent>
                </Card>
            )}
        </div>
    );
}
