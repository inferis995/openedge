import { isAxiosError } from 'axios';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { Search } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';

/** A batch or a recipe that is loading, that failed to, or that does not exist: only the second can be tried again. */
export function LoadState({ isLoading, error, onRetry, missing, back, skeleton }: {
    isLoading: boolean; error: unknown; onRetry: () => void; missing: string; back: { to: string; label: string }; skeleton: 'cards' | 'form';
}) {
    const { t } = useTranslation();
    if (isAxiosError(error) && error.response?.status === 404) {
        return (
            <div className="rounded-lg border bg-card">
                <EmptyState icon={Search} title={missing} description={t('batch.missing_hint')}
                    action={<Button variant="outline" asChild><Link to={back.to}>{back.label}</Link></Button>} />
            </div>
        );
    }
    return <QueryState isLoading={isLoading} error={error} onRetry={onRetry} errorTitle={t('batch.load_failed')} skeleton={skeleton}><span /></QueryState>;
}
