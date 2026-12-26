import { useState, type ReactNode } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { AxiosError, isAxiosError } from 'axios';
import { CheckCircle2, Loader2 } from '@/components/icons';
import { alarmsApi } from '@/api/alarms';
import type { AlarmState } from '@/api/alarmWorkflow';
import { AlarmTrendLink } from '@/components/alarms/AlarmTrendLink';
import { AlarmStateBadge, AlarmStatusBadge, SeverityBadge } from '@/components/alarms/SeverityBadge';
import { IncidentFromAlarmButton } from '@/components/incidents/FromAlarmButton';
import { FavoriteStar } from '@/components/mobile/FavoriteStar';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Textarea } from '@/components/ui/textarea';
import { ConnectionBanner } from '@/components/verticals/kit';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { alarmTypeBadgeLabel } from '@/lib/alarmTypes';
import { formatLiveValue } from '@/lib/format';
import { timeAgo } from '@/lib/relativeTime';
import { cn } from '@/lib/utils';

const MAX_COMMENT = 500;

function Fact({ label, note, children }: { label: string; note?: ReactNode; children: ReactNode }) {
    return (
        <div className="min-w-0 px-4 py-3">
            <div className="text-sm text-muted-foreground">{label}</div>
            <div className="break-words pt-1 text-2xl font-semibold leading-tight">{children}</div>
            {note && <div className="pt-0.5 text-xs text-muted-foreground">{note}</div>}
        </div>
    );
}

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
            void qc.invalidateQueries({ queryKey: ['alarm-console'] });
        },
        onError: (e) => {
            const data = (e as AxiosError<{ error?: string; code?: string }>).response?.data;
            toast.error(data?.code === 'comment_required'
                ? t('alarmwf.code.comment_required')
                : data?.error || t('alarmsPage.ack_failed'));
        },
    });

    const crumbs = [{ label: t('nav.alarms'), to: '/alarms' }];
    if (isLoading) return <PageSkeleton variant="form" rows={4} />;
    // Gone (or never this organization's): say so. Anything else failed to
    // load: say that, with a retry.
    const failed = isAxiosError(error) && (!error.response || error.response.status >= 500);
    if (failed) {
        return (
            <div className="space-y-6">
                <PageHeader breadcrumbs={crumbs} title={t('coreTables.alarm.title_n', { id: alarmId })} />
                <ConnectionBanner errors={error ? [error] : []} />
                <ErrorState title={t('coreTables.alarm.load_error')} error={error} onRetry={() => void refetch()} />
            </div>
        );
    }
    if (!alarm) {
        return (
            <div className="space-y-6">
                <PageHeader breadcrumbs={crumbs} title={t('coreTables.alarm.title')} />
                <EmptyState className="rounded-lg border bg-card" icon={CheckCircle2} title={t('mobile.alarm.not_found')} description={t('mobile.alarm.not_found_desc')}
                    action={<Button variant="outline" asChild><Link to="/alarms">{t('mobile.alarm.back')}</Link></Button>} />
            </div>
        );
    }
    const fmt = (ts?: string | null) => (ts ? new Date(ts).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'medium' }) : '–');
    const ago = (ts: string) => timeAgo(Date.parse(ts), i18n.language);
    // With the alarm workflow an alarm back to normal waits for its
    // acknowledgement too (RTNUN).
    const ackable = alarm.state
        ? alarm.state === 'UNACK' || alarm.state === 'RTNUN' || alarm.state === 'SHLVD' || alarm.state === 'DSUPR'
            ? !alarm.ack_time : false
        : alarm.status === 'ACTIVE' && !alarm.ack_time && !alarm.clear_time;
    const commentRequired = !!alarm.comment_required;
    // A power peak is in kW, whatever the unit of the meter's tag.
    const unit = alarm.alarm_type === 'energy_peak' ? 'kW' : alarm.unit;
    const value = alarm.value_at_trigger != null
        ? `${formatLiveValue(alarm.value_at_trigger, 2)}${unit ? ' ' + unit : ''}` : '–';
    const typeName = alarm.alarm_type ? alarmTypeBadgeLabel(alarm.alarm_type) : '';
    const side = ackable || !!alarm.ack_time;

    return (
        <div className="space-y-6">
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
                <div className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-1 text-sm">
                    <SeverityBadge severity={alarm.severity} active={!alarm.clear_time} />
                    {alarm.state && alarm.state !== 'NORM' ? <AlarmStateBadge state={alarm.state as AlarmState} /> : <AlarmStatusBadge status={alarm.status} />}
                    {ackable && alarm.clear_time && alarm.state !== 'RTNUN' && <span className="text-muted-foreground">{t('mobile.alarm.still_to_ack')}</span>}
                </div>
            </PageHeader>
            <ConnectionBanner errors={error ? [error] : []} lastUpdate={dataUpdatedAt || undefined} />
            <div className={cn('grid items-start gap-6', side ? 'lg:grid-cols-[minmax(0,1fr)_24rem]' : 'max-w-4xl')}>
                <div className="grid divide-y rounded-lg border bg-card sm:grid-cols-2 sm:divide-x sm:divide-y-0 lg:col-start-1">
                    <Fact label={t('mobile.alarm.value')}>{value}</Fact>
                    <Fact label={t('mobile.alarm.raised')} note={fmt(alarm.trigger_time)}>{ago(alarm.trigger_time)}</Fact>
                </div>
                {side && (
                    <section className="space-y-4 rounded-lg border bg-card p-4 lg:col-start-2 lg:row-span-2 lg:row-start-1">
                        {ackable ? (
                            <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); ack.mutate(); }}>
                                <Field label={commentRequired ? t('mobile.alarm.comment_label_required') : t('mobile.alarm.comment_label')} htmlFor="ack-comment">
                                    <Textarea id="ack-comment" value={comment} maxLength={MAX_COMMENT} rows={4}
                                        onChange={(e) => setComment(e.target.value)} placeholder={t('mobile.alarm.comment_placeholder')}
                                        className="text-base md:text-sm" aria-describedby="ack-comment-count" />
                                    <p id="ack-comment-count" className={cn('text-right text-xs text-muted-foreground', !comment && 'sr-only')}>{comment.length}/{MAX_COMMENT}</p>
                                </Field>
                                <Button type="submit" className="min-h-12 w-full text-base" disabled={!online || ack.isPending || (commentRequired && !comment.trim())}>
                                    {ack.isPending ? <Loader2 className="size-4 animate-spin" /> : <CheckCircle2 className="size-5" aria-hidden />}
                                    {t('alarmsPage.ack')}
                                </Button>
                            </form>
                        ) : (
                            <dl className="space-y-3 text-sm">
                                <div>
                                    <dt className="text-muted-foreground">{t('mobile.alarm.acked_by')}</dt>
                                    <dd className="pt-0.5 font-medium">{alarm.bg_ack_user || '–'}</dd>
                                    <dd className="text-muted-foreground">{fmt(alarm.ack_time)}</dd>
                                </div>
                                {alarm.ack_comment && (
                                    <div>
                                        <dt className="text-muted-foreground">{t('mobile.alarm.comment')}</dt>
                                        <dd className="whitespace-pre-wrap break-words pt-0.5">{alarm.ack_comment}</dd>
                                    </div>
                                )}
                            </dl>
                        )}
                    </section>
                )}
                <DetailList className="rounded-lg border bg-card px-4 lg:col-start-1">
                    {alarm.clear_time && <DetailItem label={t('mobile.alarm.cleared')}>{fmt(alarm.clear_time)}</DetailItem>}
                    {typeName && <DetailItem label={t('mobile.alarm.type')}>{typeName}</DetailItem>}
                    <DetailItem label={t('mobile.alarm.where')}><span className="break-words">{[alarm.site_name, alarm.area_name, alarm.gateway_name].filter(Boolean).join(', ') || '–'}</span></DetailItem>
                    <DetailItem label={t('mobile.alarm.address')}><span className="break-all font-mono text-xs">{alarm.tag_code}</span></DetailItem>
                </DetailList>
            </div>
        </div>
    );
}
