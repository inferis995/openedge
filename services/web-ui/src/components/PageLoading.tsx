import { Loader2 } from '@/components/icons';
import { useTranslation } from 'react-i18next';

/** In the place of a page while its file is downloaded (lib/lazyPage). */
export default function PageLoading() {
    const { t } = useTranslation();
    return (
        <div role="status" className="flex min-h-[50vh] w-full items-center justify-center text-muted-foreground">
            <Loader2 className="h-6 w-6 animate-spin" aria-hidden />
            <span className="sr-only">{t('common.loading')}</span>
        </div>
    );
}
