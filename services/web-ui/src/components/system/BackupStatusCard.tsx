import { useState, type ReactNode } from 'react';
import { AlertTriangle } from '@/components/icons';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { backupApi, type BackupJob, type BackupOverview, type PreviousDatabase } from '@/api/backup';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { StatusBadge } from '@/components/ui/status-badge';
import { showApiError } from '@/lib/api-error-handler';
import { fileSize, howLong, isRunning, when, whenIn } from '@/lib/backup';
import { confirmAction } from '@/lib/confirm';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

interface Props {
    overview?: BackupOverview;
    /** The status could not be read: normal for some seconds during a restore. */
    unreachable: boolean;
    onChanged: () => void;
}

const jobTone: Record<string, StatusTone> = { ok: 'good', warning: 'warning', failed: 'critical', skipped: 'neutral', running: 'info' };

const Notice = ({ tone, title, children }: { tone: 'warning' | 'critical'; title: string; children?: ReactNode }) => (
    <Alert variant={tone === 'critical' ? 'destructive' : 'warning'}>
        <AlertTriangle aria-hidden />
        <AlertTitle>{title}</AlertTitle>
        {children && <AlertDescription className="break-words text-muted-foreground">{children}</AlertDescription>}
    </Alert>
);

const Fact = ({ label, value, children }: { label: string; value: ReactNode; children?: ReactNode }) => (
    <div className="min-w-0 py-3 sm:py-0">
        <dt className="text-sm text-muted-foreground">{label}</dt>
        <dd className="text-sm">
            <span className="block text-base font-semibold">{value}</span>
            {children && <span className="block text-muted-foreground">{children}</span>}
        </dd>
    </div>
);

/** What is known about the backups: the last results, what comes next, what is under way. */
const BackupStatusCard = ({ overview: o, unreachable, onChanged }: Props) => {
    const { t } = useTranslation();
    const [starting, setStarting] = useState(false);

    const start = async (what: () => Promise<BackupJob>) => {
        setStarting(true);
        try {
            await what();
        } catch (e) {
            showApiError(e);
        } finally {
            setStarting(false);
            onChanged();
        }
    };

    const dropPrevious = async ({ name, replaced_at }: PreviousDatabase) => {
        if (!(await confirmAction({ title: t('backup.previous_delete', { when: when(replaced_at) }), description: t('backup.previous_delete_desc'), destructive: true }))) return;
        try {
            await backupApi.dropPrevious(name);
            toast.success(t('backup.previous_deleted'));
        } catch (e) {
            showApiError(e);
        }
        onChanged();
    };

    const restartServices = async () => {
        if (!(await confirmAction({ title: t('ask.restart_services'), description: t('ask.restart_services_desc'), confirmLabel: t('ask.restart') }))) return;
        try {
            await backupApi.restartServices();
            toast.success(t('backup.restarting'));
        } catch (e) {
            showApiError(e);
        }
    };

    if (!o) {
        return (
            <SettingsCard title={t('backup.status')} description={t('backup.status_desc')}>
                {unreachable
                    ? <Notice tone="warning" title={t('backup.unreachable')} />
                    : <div aria-busy="true" aria-label={t('backup.loading')} className="grid gap-4 sm:grid-cols-4">{[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-16" />)}</div>}
            </SettingsCard>
        );
    }

    const job = isRunning(o.job) ? o.job : null;
    const good = o.last_success;
    const test = o.last_test;
    const restored = o.last_restore;

    return (
        <SettingsCard title={t('backup.status')} description={t('backup.status_desc')}
            footer={
                <>
                    <Button variant="outline" disabled={starting || !!job} onClick={() => void start(backupApi.test)} title={t('backup.test_now_hint')}>{t('backup.test_now')}</Button>
                    <Button disabled={starting || !!job} onClick={() => void start(backupApi.run)}>{t('backup.run_now')}</Button>
                </>
            }>
            <div className="space-y-5">
                {unreachable && <Notice tone="warning" title={t('backup.unreachable')} />}
                {!o.writable && <Notice tone="critical" title={t('backup.not_writable')}>{t('backup.not_writable_desc')}</Notice>}
                {!o.enabled && !job && <Notice tone="warning" title={t('backup.off')}>{t('backup.off_desc')}</Notice>}
                {o.last_backup?.status === 'failed' && !job && (
                    <Notice tone="critical" title={t('backup.last_failed', { when: when(o.last_backup.started_at) })}>{o.last_backup.message}</Notice>
                )}
                {o.last_backup?.status === 'warning' && !job && (
                    <Notice tone="warning" title={t('backup.last_warning')}>{o.last_backup.message}</Notice>
                )}
                {test?.status === 'failed' && !job && (
                    <Notice tone="critical" title={t('backup.test_failed', { when: when(test.started_at) })}>{test.message}</Notice>
                )}

                {job && (
                    <div className="space-y-2" aria-live="polite">
                        <p className="flex items-baseline gap-3 text-sm">
                            <span className="font-semibold">{t(`backup.job.${job.kind}`)}</span>
                            {job.phase && <span className="text-muted-foreground">{t(`backup.phase.${job.phase}`, { defaultValue: job.phase })}</span>}
                            {job.percent > 0 && <span className="ml-auto font-medium">{job.percent}%</span>}
                        </p>
                        <div className="h-2 overflow-hidden rounded-[2px] bg-secondary" role="progressbar" aria-valuemin={0} aria-valuemax={100}
                            aria-valuenow={job.percent || undefined} aria-label={t(`backup.job.${job.kind}`)}>
                            <div className={cn('h-full bg-signal-info transition-all', !job.percent && 'w-1/4 animate-pulse')}
                                style={job.percent ? { width: `${job.percent}%` } : undefined} />
                        </div>
                        {job.kind === 'restore' && <p className="text-sm text-muted-foreground">{t('backup.restore_running_note')}</p>}
                    </div>
                )}

                <dl className="divide-y sm:grid sm:grid-cols-2 sm:gap-6 sm:divide-y-0 lg:grid-cols-4">
                    <Fact label={t('backup.last_good')} value={good ? when(good.started_at) : <StatusBadge tone="warning">{t('backup.never')}</StatusBadge>}>
                        {!!good?.size_bytes && fileSize(good.size_bytes)}
                    </Fact>
                    <Fact label={t('backup.next')} value={o.next_run ? whenIn(o.next_run, o.timezone) : t('backup.none')}>
                        {!o.active ? t('backup.standby') : o.next_run && t('backup.server_time', { zone: o.timezone })}
                    </Fact>
                    <Fact label={t('backup.last_test')} value={test ? <StatusBadge tone={jobTone[test.status] ?? 'neutral'} className="text-sm">{t(`backup.result_test.${test.status}`)}</StatusBadge> : t('backup.test_never')}>
                        {test && <>{when(test.started_at)}{test.status === 'ok' && test.report && `, ${t('backup.test_took', { time: howLong(test.report.seconds) })}`}{test.status === 'skipped' && test.message && <span className="block">{test.message}</span>}</>}
                    </Fact>
                    <Fact label={t('backup.free_space')} value={fileSize(o.free_bytes)}>
                        {o.encrypted ? t('backup.is_encrypted') : t('backup.not_encrypted')}, {o.offsite ? t('backup.has_offsite') : t('backup.no_offsite')}
                    </Fact>
                </dl>

                {restored && !job && (
                    <div className="flex flex-col gap-3 border-t pt-4 text-sm sm:flex-row sm:items-start sm:justify-between">
                        <div className="min-w-0 space-y-1">
                            <p className="flex flex-wrap items-center gap-x-3 gap-y-1">
                                <span className="font-semibold">{t('backup.last_restore')}</span>
                                <StatusBadge tone={jobTone[restored.status] ?? 'neutral'}>{t(`backup.result.${restored.status}`)}</StatusBadge>
                                <span className="text-muted-foreground">{when(restored.finished_at ?? restored.started_at)}</span>
                            </p>
                            <p className="break-all font-mono text-xs text-muted-foreground">{restored.filename}</p>
                            {restored.message && <p className="break-words">{restored.message}</p>}
                            {restored.status === 'failed' && <p>{t('backup.restore_untouched')}</p>}
                            {restored.status !== 'failed' && restored.report && <p className="text-muted-foreground">{t('backup.restore_took', { time: howLong(restored.report.seconds) })}</p>}
                        </div>
                        {restored.status !== 'failed' && restored.report && (
                            <Button variant="outline" size="sm" onClick={() => void restartServices()}>{t('backup.restart_services')}</Button>
                        )}
                    </div>
                )}

                {o.previous_databases.map((p) => (
                    <div key={p.name} className="flex flex-col gap-3 border-t pt-4 text-sm sm:flex-row sm:items-start sm:justify-between">
                        <div className="min-w-0 space-y-1">
                            <p className="font-semibold">{t('backup.previous', { when: when(p.replaced_at), size: fileSize(p.size_bytes) })}</p>
                            <p className="text-muted-foreground">{t('backup.previous_desc')}</p>
                            <p className="break-all font-mono text-xs text-muted-foreground">./scripts/restore.sh --undo {p.name}</p>
                        </div>
                        <Button variant="outline" size="sm" disabled={!!job} onClick={() => void dropPrevious(p)}>{t('backup.previous_free')}</Button>
                    </div>
                ))}
            </div>
        </SettingsCard>
    );
};

export default BackupStatusCard;
