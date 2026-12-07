import type { ReactNode } from 'react';
import { AlertTriangle, RotateCw } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { Skeleton } from '@/components/ui/skeleton';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';
import { formatApiError } from '@/lib/api-error-handler';

interface ErrorStateProps {
    /** What failed, in the user's words ("I gateway non sono stati caricati"). */
    title?: ReactNode;
    /** The error itself: an Error, an axios error, a string. Its message is shown under the title. */
    error?: unknown;
    onRetry?: () => void;
    className?: string;
}

/**
 * What a page or a block shows when its data did not load: what failed, why,
 * and a button to try again. "Errore" in a toast that disappears left an
 * empty page and nothing to do.
 */
export function ErrorState({ title, error, onRetry, className }: ErrorStateProps) {
    const { t } = useTranslation();
    const detail = error ? formatApiError(error).message : '';
    return (
        <div role="alert" className={cn('flex flex-col items-center justify-center gap-3 rounded-lg border border-status-critical/30 bg-status-critical/5 px-4 py-10 text-center', className)}>
            <div className="flex size-12 items-center justify-center rounded-full bg-status-critical/10 text-status-critical">
                <AlertTriangle className="size-6" aria-hidden />
            </div>
            <div className="max-w-md space-y-1">
                <p className="font-semibold">{title ?? t('shell.state.error_title')}</p>
                {detail && <p className="break-words text-sm text-muted-foreground">{detail}</p>}
            </div>
            {onRetry && (
                <Button variant="outline" size="sm" onClick={onRetry} className="gap-2">
                    <RotateCw className="size-4" aria-hidden /> {t('shell.state.retry')}
                </Button>
            )}
        </div>
    );
}

/**
 * The shape of the page while it loads, instead of "Caricamento…": the eye
 * finds the table where it will be, and nothing jumps when it arrives.
 */
export function PageSkeleton({ variant = 'table', rows = 6, className }: { variant?: 'table' | 'cards' | 'form'; rows?: number; className?: string }) {
    const { t } = useTranslation();
    return (
        <div className={cn('space-y-4', className)} aria-busy="true" aria-live="polite">
            <span className="sr-only">{t('common.loading')}</span>
            {variant === 'cards' && (
                <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                    {Array.from({ length: rows }).map((_, i) => (
                        <div key={i} className="space-y-3 rounded-lg border bg-card p-4">
                            <Skeleton className="h-5 w-2/3" />
                            <Skeleton className="h-4 w-1/2" />
                            <Skeleton className="h-16 w-full" />
                        </div>
                    ))}
                </div>
            )}
            {variant === 'table' && (
                <div className="rounded-lg border bg-card">
                    <div className="flex gap-4 border-b px-4 py-3">
                        <Skeleton className="h-8 w-64" />
                        <Skeleton className="ml-auto h-8 w-24" />
                    </div>
                    {Array.from({ length: rows }).map((_, i) => (
                        <div key={i} className="flex gap-4 border-b px-4 py-3 last:border-0">
                            <Skeleton className="h-4 w-1/4" />
                            <Skeleton className="h-4 w-1/3" />
                            <Skeleton className="h-4 flex-1" />
                        </div>
                    ))}
                </div>
            )}
            {variant === 'form' && (
                <div className="space-y-5 rounded-lg border bg-card p-5">
                    {Array.from({ length: rows }).map((_, i) => (
                        <div key={i} className="space-y-2">
                            <Skeleton className="h-4 w-40" />
                            <Skeleton className="h-9 w-full max-w-md" />
                        </div>
                    ))}
                </div>
            )}
        </div>
    );
}

interface QueryStateProps {
    isLoading: boolean;
    error?: unknown;
    onRetry?: () => void;
    errorTitle?: ReactNode;
    skeleton?: 'table' | 'cards' | 'form';
    children: ReactNode;
}

/** Loading → skeleton, failed → error with retry, otherwise the content. */
export function QueryState({ isLoading, error, onRetry, errorTitle, skeleton = 'table', children }: QueryStateProps) {
    if (isLoading) return <PageSkeleton variant={skeleton} />;
    if (error) return <ErrorState title={errorTitle} error={error} onRetry={onRetry} />;
    return <>{children}</>;
}
