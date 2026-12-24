import type { HistoryTag } from '@/api/history';

export interface ExportDialogProps {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    tags: Pick<HistoryTag, 'id' | 'name' | 'path' | 'unit' | 'data_type'>[];
    /** Epoch ms, or what the API understands (now-8h, today). */
    period: { start: number | string; end: number | string };
    tz: string;
}

/** Exports the history of some tags to CSV or Excel, as the server makes it. */
export function ExportDialog(_: ExportDialogProps) {
    return null;
}
