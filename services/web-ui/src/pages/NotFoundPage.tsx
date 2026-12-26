import { useLocation, useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Logo } from '@/components/Logo';
import { Button } from '@/components/ui/button';

export default function NotFoundPage() {
    const navigate = useNavigate();
    const { pathname } = useLocation();
    const { t } = useTranslation();
    return (
        <main className="flex min-h-dvh flex-col bg-background px-5 py-6 sm:px-10">
            <Logo className="text-xl" markClassName="size-7 text-primary" />
            <div className="m-auto w-full max-w-md space-y-6">
                <div className="space-y-2">
                    <h1 className="text-2xl font-semibold">{t('notFound.title')}</h1>
                    <p className="text-sm text-muted-foreground">{t('notFound.desc')}</p>
                    <p className="break-all font-mono text-sm">{pathname}</p>
                </div>
                <div className="flex flex-wrap gap-2">
                    <Button onClick={() => navigate('/')}>{t('nav.dashboard')}</Button>
                    <Button variant="outline" onClick={() => navigate(-1)}>{t('common.back')}</Button>
                </div>
            </div>
        </main>
    );
}
