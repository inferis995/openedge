import { useRef, type ReactNode } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, Loader2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Card, CardDescription, CardTitle } from '@/components/ui/card';
import { formatApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';

export interface MadeFile { blob: Blob; name: string }

/** A file to download: what it is, a button, and how it went. */
export function DownloadCard({ title, description, button, file, blocked, children }: {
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
        <Card className="flex flex-col gap-3 p-4">
            <div className="space-y-1">
                <CardTitle>{title}</CardTitle>
                <CardDescription>{description}</CardDescription>
            </div>
            {children}
            <div className="mt-auto grid gap-2">
                <div className="flex flex-wrap items-center gap-2">
                    <Button variant="outline" disabled={!!blocked || run.isPending} onClick={() => run.mutate()}>
                        {run.isPending ? <Loader2 size={16} className="animate-spin" aria-hidden /> : <Download size={16} aria-hidden />}
                        {run.isPending ? t('reportsPage.preparing') : button}
                    </Button>
                    {run.isPending && <Button variant="ghost" onClick={() => stop.current?.abort()}>{t('common.cancel')}</Button>}
                </div>
                <div role="status" className="text-sm empty:hidden">
                    {blocked ? <p className="text-muted-foreground">{blocked}</p>
                        : run.error ? <p className="break-words text-status-critical">{t('reportsPage.failed', { reason: formatApiError(run.error).message })}</p>
                            : run.data ? <p className="break-all text-muted-foreground">{t('reportsPage.downloaded', { name: run.data })}</p> : null}
                </div>
            </div>
        </Card>
    );
}
