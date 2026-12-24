import i18n from '@/i18n';
import type { BackupJob } from '@/api/backup';

/** 1536 → "1.5 KB", in the reader's number format. */
export function fileSize(n: number): string {
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0;
    for (; n >= 1024 && i < units.length - 1; i++) n /= 1024;
    return `${n.toLocaleString(i18n.language, { maximumFractionDigits: i === 0 ? 0 : 1 })} ${units[i]}`;
}

/** A moment, in the reader's time zone. */
export function when(at: string): string {
    return new Date(at).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'short' });
}

/** The same moment as the server's clock shows it: schedules are set on that one. */
export function whenIn(at: string, timeZone: string): string {
    try {
        return new Date(at).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'short', timeZone });
    } catch {
        return when(at);
    }
}

/** How long, to the detail that matters: "8 s", "4 min", "2 h 10 min". */
export function howLong(seconds: number): string {
    if (seconds < 90) return `${Math.max(1, Math.round(seconds))} s`;
    const minutes = Math.round(seconds / 60);
    if (minutes < 90) return `${minutes} min`;
    return minutes % 60 ? `${Math.floor(minutes / 60)} h ${minutes % 60} min` : `${minutes / 60} h`;
}

export const isRunning = (j: BackupJob | null | undefined): boolean => j?.status === 'running';
