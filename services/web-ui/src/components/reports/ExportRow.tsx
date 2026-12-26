import { useId, useRef, type ReactNode } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, Loader2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { formatApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';

export interface MadeFile { blob: Blob; name: string }

/** One thing that can be had as a file: what it is, its settings, its button. */
export function ExportRow({ title, description, children, action }: { title: string; description: string; children?: ReactNode; action: ReactNode }) {
    const id = useId();
    return (
        <div role="group" aria-labelledby={id} className="grid items-start gap-x-6 gap-y-3 p-4 md:grid-cols-[13rem_minmax(0,1fr)_auto]">
            <h3 id={id} className="text-sm font-medium">{title}</h3>
            <div className="grid min-w-0 gap-3 max-md:-mt-2">
                <p className="max-w-[72ch] text-sm text-muted-foreground">{description}</p>
                {children}
            </div>
            {action}
        </div>
    );
}

/** A file made at the press of a button, and how it went. */
export function DownloadRow({ title, description, button, file, blocked, children }: {
    title: string;
    description: string;
    button: string;
    file: (signal: AbortSignal) => Promise<MadeFile>;
    /** Why it cannot be asked for now. */
    blocked?: string;
    children?: ReactNode;
}) {
    const { t } = useTranslation();
    const stop = useRef<AbortController | null>(null);
    const run = useMutation({
        mutationFn: async () => {
            stop.current = new AbortController();
            const { signal } = stop.current;
            try {
                const made = await file(signal);
                saveBlob(made.blob, made.name);
                return made.name;
            } catch (e) {
                if (signal.aborted) return null;
                throw e;
            }
        },
    });
    return (
        <ExportRow title={title} description={description} action={(
            <div className="flex flex-wrap gap-2 md:flex-col">
                <Button variant="outline" className="md:min-w-44" disabled={!!blocked || run.isPending} onClick={() => run.mutate()}>
                    {run.isPending ? <Loader2 size={16} className="animate-spin" aria-hidden /> : <Download size={16} aria-hidden />}
                    {run.isPending ? t('reportsPage.preparing') : button}
                </Button>
                {run.isPending && <Button variant="ghost" onClick={() => stop.current?.abort()}>{t('common.cancel')}</Button>}
            </div>
        )}>
            {children}
            <div role="status" className="text-sm empty:hidden">
                {blocked ? <p className="text-status-warning">{blocked}</p>
                    : run.error ? <p className="break-words text-status-critical">{t('reportsPage.failed', { reason: formatApiError(run.error).message })}</p>
                        : run.data ? <p className="break-all">{t('reportsPage.downloaded', { name: run.data })}</p> : null}
            </div>
        </ExportRow>
    );
}
