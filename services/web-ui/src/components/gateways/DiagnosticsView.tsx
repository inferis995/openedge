import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { AlertTriangle, Info } from '@/components/icons';
import type { DriverStatus, GatewayDiagnostics } from '@/api/gateways';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { formatBytes } from '@/lib/format';
import { formatScanRate } from '@/lib/gatewayDrivers';
import { gatewayState, notGood } from '@/lib/gatewayStatus';
import { qualityHint, qualityLabel, qualityTone } from '@/lib/quality';

/** Under a figure with nothing to add: the figures of a row stay on one line. */
const NOTHING = '\u00a0';

const boxed = 'overflow-x-auto rounded-lg border bg-card';

/** What a gateway's driver says of the device and of its tags. */
export function DiagnosticsView({ data }: { data: GatewayDiagnostics }) {
    const { t, i18n } = useTranslation();
    const time = (at: string) => new Date(at).toLocaleString(i18n.language, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit' });
    const number = (n: number) => n.toLocaleString(i18n.language);
    const { driver: d } = data;
    const state = gatewayState({ ...data, state: d?.state });

    if (!d) {
        return (
            <Alert variant={state === 'disabled' ? 'info' : 'warning'}>
                {state === 'disabled' ? <Info aria-hidden /> : <AlertTriangle aria-hidden />}
                <AlertTitle>{t(state === 'disabled' ? 'gatewayDiagnostics.disabled' : 'gatewayDiagnostics.nothing')}</AlertTitle>
                <AlertDescription>{t(state === 'disabled' ? 'gatewayDiagnostics.disabled_desc' : 'gatewayDiagnostics.nothing_desc')}</AlertDescription>
            </Alert>
        );
    }

    const old = !data.current || data.silent;
    const heard = time(data.received_at ?? d.at);
    const unconfirmed = d.writes_unconfirmed ?? 0;
    const wrong = notGood(d.tags);
    const problems = d.problems ?? [];
    return (
        <div className="space-y-6">
            {old && (
                <Alert variant={state === 'disabled' ? 'info' : 'warning'}>
                    {state === 'disabled' ? <Info aria-hidden /> : <AlertTriangle aria-hidden />}
                    <AlertTitle>{t('gatewayDiagnostics.old', { time: heard })}</AlertTitle>
                    <AlertDescription>{t(`gatewayDiagnostics.old_${state === 'disabled' ? 'disabled' : data.current ? 'silent' : 'stopped'}`)}</AlertDescription>
                </Alert>
            )}
            {!old && d.state === 'simulated' && (
                <Alert variant="info"><Info aria-hidden /><AlertDescription>{t('gatewayDiagnostics.simulated')}</AlertDescription></Alert>
            )}
            {d.state === 'error' && (
                <Alert variant={old ? 'default' : 'destructive'}>
                    <AlertTriangle aria-hidden />
                    <AlertTitle>{t('gatewayDiagnostics.error', { time: time(d.since) })}</AlertTitle>
                    {d.error && <AlertDescription className="break-words">{d.error}</AlertDescription>}
                </Alert>
            )}
            {d.device === 'backup' && (
                <Alert variant="warning">
                    <AlertTriangle aria-hidden />
                    <AlertTitle>{t('gatewayDiagnostics.backup')}</AlertTitle>
                    <AlertDescription>{t('gatewayDiagnostics.backup_desc')}</AlertDescription>
                </Alert>
            )}

            <KpiGrid>
                <KpiTile label={t('gatewayDiagnostics.good')} value={number(d.tags.good)} 
                    period={[t('gatewayDiagnostics.of_tags', { count: d.tags.total }), d.tags.forced > 0 && t('gatewayDiagnostics.forced', { count: d.tags.forced })].filter(Boolean).join(', ')} />
                <KpiTile label={t('gatewayDiagnostics.not_good')} value={number(wrong)} tone={wrong > 0 && !old ? 'critical' : undefined}
                    period={d.tags.uncertain > 0 ? t('gatewayDiagnostics.uncertain', { count: d.tags.uncertain }) : NOTHING} />
                <KpiTile label={t('gatewayDiagnostics.waiting')} value={number(d.tags.waiting)}
                    period={d.tags.disabled > 0 ? t('gatewayDiagnostics.disabled_tags', { count: d.tags.disabled }) : NOTHING} />
                <KpiTile label={t('gatewayDiagnostics.drops')} value={number(d.drops)} period={t('gatewayDiagnostics.since_start')} help={t('gatewayDiagnostics.drops_help')} />
                <KpiTile label={t('gatewayDiagnostics.writes')} value={number(d.writes_ok)} help={unconfirmed > 0 && t('gatewayDiagnostics.writes_unconfirmed_help')}
                    period={d.writes_failed + unconfirmed > 0 ? (
                        <span className="font-medium text-status-warning">
                            {d.writes_failed > 0 && <span className="block truncate">{t('gatewayDiagnostics.writes_failed', { count: d.writes_failed })}</span>}
                            {unconfirmed > 0 && <span className="block truncate">{t('gatewayDiagnostics.writes_unconfirmed', { count: unconfirmed })}</span>}
                        </span>
                    ) : NOTHING} />
                <KpiTile label={t('gatewayDiagnostics.backlog')} value={formatBytes(d.backlog_bytes)} tone={d.backlog_bytes > 0 && !old ? 'warning' : undefined}
                    period={NOTHING} help={t('gatewayDiagnostics.backlog_help')} />
            </KpiGrid>

            <Section title={t('gatewayDiagnostics.problems')}
                description={wrong > problems.length && problems.length > 0 ? t('gatewayDiagnostics.problems_some', { count: problems.length }) : undefined}>
                <div className={boxed}>
                    {problems.length === 0 ? (
                        <p className="px-4 py-6 text-sm text-muted-foreground">
                            {t(d.tags.total === 0 ? 'gatewayDiagnostics.no_tags' : d.tags.waiting > 0 ? 'gatewayDiagnostics.only_waiting' : 'gatewayDiagnostics.all_good')}
                        </p>
                    ) : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('gatewayDiagnostics.col_tag')}</TableHead>
                                    <TableHead>{t('gatewayDiagnostics.col_problem')}</TableHead>
                                    <TableHead>{t('gatewayDiagnostics.col_why')}</TableHead>
                                    <TableHead>{t('gatewayDiagnostics.col_since')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {problems.map((p) => (
                                    <TableRow key={p.tag_id}>
                                        <TableCell>
                                            <div>
                                                <Link to={`/tags?gateway_id=${data.id}&q=${encodeURIComponent(p.address)}`} className="font-medium hover:underline">{p.alias || p.address}</Link>
                                                {p.alias && <span className="block break-all font-mono text-xs text-muted-foreground">{p.address}</span>}
                                            </div>
                                        </TableCell>
                                        <TableCell><StatusBadge tone={qualityTone(p.quality, p.reason)}>{qualityLabel(t, p.quality, p.reason)}</StatusBadge></TableCell>
                                        <TableCell>
                                            <div className="max-w-[60ch]">
                                                {qualityHint(t, p.quality, p.reason)}
                                                {p.message && <span className="block break-words text-xs text-muted-foreground">{p.message}</span>}
                                            </div>
                                        </TableCell>
                                        <TableCell className="whitespace-nowrap text-muted-foreground">{time(p.since)}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </Section>

            {!!d.scans?.length && <ScanTimes scans={d.scans} old={old} />}

            <Section title={t('gatewayDiagnostics.driver')}>
                <div className="rounded-lg border bg-card px-4 py-2">
                    <DetailList columns={2}>
                        <DetailItem label={t('gatewayDiagnostics.last_data')}>{heard}</DetailItem>
                        <DetailItem label={t('gatewayDiagnostics.started')}>{time(d.started_at)}</DetailItem>
                        <DetailItem label={t('gatewayDiagnostics.reads')}>{number(d.reads)}</DetailItem>
                        <DetailItem label={t('gatewayDiagnostics.published')}>{number(d.published)}</DetailItem>
                        {d.device && <DetailItem label={t('gatewayDiagnostics.device')}>{t(`gatewayDiagnostics.device_${d.device}`)}</DetailItem>}
                        <DetailItem label={t('gatewayDiagnostics.version')}>{d.version}</DetailItem>
                        {d.last_write_error && <DetailItem label={t('gatewayDiagnostics.last_write_error')}>{d.last_write_error}</DetailItem>}
                    </DetailList>
                </div>
            </Section>
        </div>
    );
}

/** How long the readings take against how often they are asked: a reading longer than its interval skips the next. */
function ScanTimes({ scans, old }: { scans: NonNullable<DriverStatus['scans']>; old: boolean }) {
    const { t, i18n } = useTranslation();
    const ms = (v: number): ReactNode => `${v.toLocaleString(i18n.language, { maximumFractionDigits: v < 10 ? 1 : 0 })} ms`;
    return (
        <Section title={t('gatewayDiagnostics.scans')} description={t('gatewayDiagnostics.scans_desc')}>
            <div className={boxed}>
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('gatewayDiagnostics.every')}</TableHead>
                            <TableHead className="text-right">{t('gatewayDiagnostics.tags')}</TableHead>
                            <TableHead className="text-right">{t('gatewayDiagnostics.last')}</TableHead>
                            <TableHead className="text-right">{t('gatewayDiagnostics.average')}</TableHead>
                            <TableHead className="text-right">{t('gatewayDiagnostics.longest')}</TableHead>
                            <TableHead className="text-right">{t('gatewayDiagnostics.skipped')}</TableHead>
                            <TableHead>{t('gatewaysPage.col_status')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {scans.map((s) => {
                            const slow = s.average_ms > s.every_ms;
                            return (
                                <TableRow key={s.every_ms}>
                                    <TableCell className="font-medium">{formatScanRate(s.every_ms)}</TableCell>
                                    <TableCell className="text-right">{s.tags.toLocaleString(i18n.language)}</TableCell>
                                    <TableCell className="text-right">{ms(s.last_ms)}</TableCell>
                                    <TableCell className="text-right">{ms(s.average_ms)}</TableCell>
                                    <TableCell className="text-right">{ms(s.longest_ms)}</TableCell>
                                    <TableCell className="text-right">{s.overruns.toLocaleString(i18n.language)}</TableCell>
                                    <TableCell>
                                        <StatusBadge tone={old ? 'neutral' : slow ? 'warning' : 'good'}>{t(slow ? 'gatewayDiagnostics.too_slow' : 'gatewayDiagnostics.in_time')}</StatusBadge>
                                    </TableCell>
                                </TableRow>
                            );
                        })}
                    </TableBody>
                </Table>
            </div>
        </Section>
    );
}
