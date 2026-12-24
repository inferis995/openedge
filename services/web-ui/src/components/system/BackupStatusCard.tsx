import { useState, type ReactNode } from 'react';
import { AlertTriangle, Loader2, PlayCircle, RefreshCw, RotateCcw, Trash2 } from '@/components/icons';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { backupApi, type BackupJob, type BackupOverview, type PreviousDatabase } from '@/api/backup';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { Button } from '@/components/ui/button';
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
    <div role="alert" className={cn('flex gap-2 rounded-md border p-3 text-sm',
        tone === 'critical' ? 'border-status-critical/30 bg-status-critical/10' : 'border-status-warning/30 bg-status-warning/10')}>
        <AlertTriangle size={16} aria-hidden className={cn('mt-0.5 shrink-0', tone === 'critical' ? 'text-status-critical' : 'text-status-warning')} />
        <div className="min-w-0 space-y-1">
            <p className="font-medium">{title}</p>
            {children && <div className="break-words text-xs text-muted-foreground">{children}</div>}
        </div>
    </div>
);

const Fact = ({ label, children }: { label: string; children: ReactNode }) => (
    <div className="space-y-1">
        <dt className="text-xs text-muted-foreground">{label}</dt>
        <dd className="space-y-0.5 text-sm">{children}</dd>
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
            <SettingsCard title={t('backup.status')}>
                {unreachable
                    ? <Notice tone="warning" title={t('backup.unreachable')} />
                    : <Loader2 size={16} className="animate-spin text-muted-foreground" aria-label={t('backup.loading')} />}
            </SettingsCard>
        );
    }

    const job = isRunning(o.job) ? o.job : null;
    const good = o.last_success;
    const test = o.last_test;
    const restored = o.last_restore;

    return (
        <SettingsCard title={t('backup.status')} description={t('backup.status_desc')}>
            <div className="space-y-4">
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
                    <div className="space-y-2 rounded-md border bg-muted/30 p-3" aria-live="polite">
                        <p className="flex items-center gap-2 text-sm font-medium">
                            <Loader2 size={16} className="shrink-0 animate-spin" aria-hidden />
                            {t(`backup.job.${job.kind}`)}
                            {job.phase && <span className="font-normal text-muted-foreground">· {t(`backup.phase.${job.phase}`, { defaultValue: job.phase })}</span>}
                            {job.percent > 0 && <span className="ml-auto tabular-nums text-muted-foreground">{job.percent}%</span>}
                        </p>
                        <div className="h-2 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuemin={0} aria-valuemax={100}
                            aria-valuenow={job.percent || undefined} aria-label={t(`backup.job.${job.kind}`)}>
                            <div className={cn('h-full rounded-full bg-primary transition-all', !job.percent && 'w-1/4 animate-pulse')}
                                style={job.percent ? { width: `${job.percent}%` } : undefined} />
                        </div>
                        {job.kind === 'restore' && <p className="text-xs text-muted-foreground">{t('backup.restore_running_note')}</p>}
                    </div>
                )}

                <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
                    <Fact label={t('backup.last_good')}>
                        {good
                            ? <>
                                <p className="font-medium">{when(good.started_at)}</p>
                                {!!good.size_bytes && <p className="text-xs text-muted-foreground">{fileSize(good.size_bytes)}</p>}
                            </>
                            : <StatusBadge tone="warning">{t('backup.never')}</StatusBadge>}
                    </Fact>
                    <Fact label={t('backup.next')}>
                        {o.next_run
                            ? <>
                                <p className="font-medium">{whenIn(o.next_run, o.timezone)}</p>
                                <p className="text-xs text-muted-foreground">{t('backup.server_time', { zone: o.timezone })}</p>
                            </>
                            : <p>{t('backup.none')}</p>}
                        {!o.active && <p className="text-xs text-muted-foreground">{t('backup.standby')}</p>}
                    </Fact>
                    <Fact label={t('backup.last_test')}>
                        {test
                            ? <>
                                <StatusBadge tone={jobTone[test.status] ?? 'neutral'}>{t(`backup.result_test.${test.status}`)}</StatusBadge>
                                <p className="text-xs text-muted-foreground">
                                    {when(test.started_at)}
                                    {test.status === 'ok' && test.report && <> · {t('backup.test_took', { time: howLong(test.report.seconds) })}</>}
                                </p>
                                {test.status === 'skipped' && <p className="text-xs text-muted-foreground">{test.message}</p>}
                            </>
                            : <p>{t('backup.test_never')}</p>}
                    </Fact>
                    <Fact label={t('backup.free_space')}>
                        <p className="font-medium">{fileSize(o.free_bytes)}</p>
                        <p className="text-xs text-muted-foreground">
                            {o.encrypted ? t('backup.is_encrypted') : t('backup.not_encrypted')} · {o.offsite ? t('backup.has_offsite') : t('backup.no_offsite')}
                        </p>
                    </Fact>
                </dl>

                <div className="flex flex-wrap gap-2">
                    <Button variant="outline" disabled={starting || !!job} onClick={() => void start(backupApi.run)}>
                        <PlayCircle size={16} className="mr-2" aria-hidden />{t('backup.run_now')}
                    </Button>
                    <Button variant="outline" disabled={starting || !!job} onClick={() => void start(backupApi.test)} title={t('backup.test_now_hint')}>
                        <RotateCcw size={16} className="mr-2" aria-hidden />{t('backup.test_now')}
                    </Button>
                </div>

                {restored && !job && (
                    <div className="space-y-2 border-t pt-4 text-sm">
                        <p className="flex flex-wrap items-center gap-2">
                            <span className="font-medium">{t('backup.last_restore')}</span>
                            <StatusBadge tone={jobTone[restored.status] ?? 'neutral'}>{t(`backup.result.${restored.status}`)}</StatusBadge>
                            <span className="text-muted-foreground">{when(restored.finished_at ?? restored.started_at)}</span>
                        </p>
                        <p className="break-all font-mono text-xs text-muted-foreground">{restored.filename}</p>
                        {restored.message && <p className="break-words text-xs">{restored.message}</p>}
                        {restored.status === 'failed' && <p className="text-xs">{t('backup.restore_untouched')}</p>}
                        {restored.status !== 'failed' && restored.report && (
                            <p className="text-xs text-muted-foreground">
                                {t('backup.restore_took', { time: howLong(restored.report.seconds) })}{' '}
                                <button type="button" className="inline-flex items-center gap-1 underline" onClick={() => void restartServices()}>
                                    <RefreshCw size={12} aria-hidden />{t('backup.restart_services')}
                                </button>
                            </p>
                        )}
                    </div>
                )}

                {o.previous_databases.map((p) => (
                    <div key={p.name} className="flex flex-col gap-3 rounded-md border p-3 text-sm sm:flex-row sm:items-start sm:justify-between">
                        <div className="min-w-0 space-y-1">
                            <p className="font-medium">{t('backup.previous', { when: when(p.replaced_at), size: fileSize(p.size_bytes) })}</p>
                            <p className="text-xs text-muted-foreground">{t('backup.previous_desc')}</p>
                            <p className="break-all font-mono text-xs text-muted-foreground">./scripts/restore.sh --undo {p.name}</p>
                        </div>
                        <Button variant="outline" size="sm" disabled={!!job} onClick={() => void dropPrevious(p)}>
                            <Trash2 size={14} className="mr-2" aria-hidden />{t('backup.previous_free')}
                        </Button>
                    </div>
                ))}
            </div>
        </SettingsCard>
    );
};

export default BackupStatusCard;
