import { useEffect, useRef } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import axios from 'axios';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { backupApi, type BackupJob } from '@/api/backup';
import type { GlobalSettings } from '@/api/system';
import BackupConfig from '@/components/system/BackupConfig';
import BackupFilesCard from '@/components/system/BackupFilesCard';
import BackupStatusCard from '@/components/system/BackupStatusCard';
import { confirmAction } from '@/lib/confirm';
import { isRunning } from '@/lib/backup';

/** A restore this server process carried out. */
const isRestored = (j?: BackupJob | null) => j?.kind === 'restore' && (j.status === 'ok' || j.status === 'warning');

interface Props {
    settings: GlobalSettings | null;
    onSaved: () => void;
}

const POLL_RUNNING = 2_000;
const POLL_IDLE = 30_000;
/** How long the server is given to start again after a restore. */
const RESTART_WAIT = 30_000;

/** Not this account's page: asking again changes nothing. */
const isRefused = (e: unknown) => axios.isAxiosError(e) && (e.response?.status === 401 || e.response?.status === 403);

/** The backup section of the settings: how it is going, the files, the settings. */
const BackupPanel = ({ settings, onSaved }: Props) => {
    const { t } = useTranslation();
    const queries = useQueryClient();
    const status = useQuery({
        queryKey: ['backup', 'status'],
        queryFn: backupApi.overview,
        retry: false,
        // Also when it cannot be read: a restore restarts the server.
        refetchInterval: (q) => {
            if (isRefused(q.state.error)) return false;
            const job = q.state.data?.job;
            return isRunning(job) || isRestored(job) || q.state.status === 'error' ? POLL_RUNNING : POLL_IDLE;
        },
    });
    const o = status.data;

    // Say how the operation the page was following ended. After a restore the
    // server has started again and remembers it only as the last of its kind.
    const following = useRef<BackupJob | null>(null);
    const restoredAt = useRef(0);
    useEffect(() => {
        if (!o) return;
        if (isRunning(o.job)) {
            following.current = o.job;
            return;
        }
        const was = following.current;
        if (!was) return;
        const last = { restore: o.last_restore, test: o.last_test, scheduled: o.last_backup, manual: o.last_backup }[was.kind];
        const ended = o.job?.id === was.id && o.job.kind === was.kind ? o.job : last;
        if (!ended || isRunning(ended)) return;
        if (isRestored(o.job)) {
            // Still the process that did it, about to start again: a page
            // reloaded now would find nobody.
            restoredAt.current ||= Date.now();
            if (Date.now() - restoredAt.current < RESTART_WAIT) return;
        }
        following.current = null;
        restoredAt.current = 0;
        if (Date.parse(ended.started_at) < Date.parse(was.started_at) - 1000) return; // an older one: this left no trace
        void queries.invalidateQueries({ queryKey: ['backup'] });
        const text = t(`backup.ended.${ended.kind === 'scheduled' ? 'manual' : ended.kind}_${ended.status}`, { defaultValue: t(`backup.result.${ended.status}`) });
        if (ended.kind === 'restore' && ended.status !== 'failed') {
            // Everything the page holds is of the other database.
            void confirmAction({ title: text, description: t('backup.reload_desc'), confirmLabel: t('backup.reload') })
                .then((ok) => { if (ok) window.location.reload(); });
        } else if (ended.status === 'ok') {
            toast.success(text);
        } else if (ended.status === 'failed') {
            toast.error(text, { description: ended.message, duration: 10_000 });
        } else {
            toast.warning(text, { description: ended.message, duration: 10_000 });
        }
    }, [o, queries, t]);

    const refresh = () => void queries.invalidateQueries({ queryKey: ['backup'] });

    return (
        <div className="space-y-6">
            <BackupStatusCard overview={o} unreachable={status.isError} onChanged={refresh} />
            <BackupFilesCard offsite={!!o?.offsite} busy={!o || isRunning(o.job)} onStarted={refresh} />
            <BackupConfig initial={settings} timeZone={o?.timezone} onSaved={() => { onSaved(); refresh(); }} />
        </div>
    );
};

export default BackupPanel;
