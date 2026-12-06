import { useEffect } from 'react';
import { useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { RefreshCw, WifiOff } from 'lucide-react';
import { Button } from '@/components/ui/button';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { OPEN_URL_EVENT, usePwaStore } from '@/pwa/register';
import { resyncPush } from '@/pwa/push';
import { safeTarget } from '@/pwa/swCore';
import { useAuthStore } from '@/stores/useAuthStore';

/**
 * What the installable app adds to every page, signed in or not: the offline
 * notice, the "new version" prompt, a tap on a notification opening its
 * alarm, and keeping this device's push subscription known to the server.
 */
export default function PwaChrome() {
    const { t } = useTranslation();
    const online = useOnlineStatus();
    const updateReady = usePwaStore((s) => s.updateReady);
    const applyUpdate = usePwaStore((s) => s.applyUpdate);
    const navigate = useNavigate();
    const userId = useAuthStore((s) => s.user?.id);
    const token = useAuthStore((s) => s.token);

    useEffect(() => {
        const open = (e: Event) => navigate(safeTarget((e as CustomEvent<string>).detail));
        window.addEventListener(OPEN_URL_EVENT, open);
        return () => window.removeEventListener(OPEN_URL_EVENT, open);
    }, [navigate]);

    useEffect(() => {
        if (token) void resyncPush(userId);
    }, [token, userId]);

    return (
        <>
            {!online && (
                // The data on screen is the last that arrived: say so, rather
                // than let a frozen value pass for a live one.
                <div role="status" aria-live="polite"
                    className="fixed inset-x-0 top-0 z-[70] flex items-center justify-center gap-2 bg-amber-600 px-3 pt-[env(safe-area-inset-top)] text-sm font-medium text-white min-h-9">
                    <WifiOff className="size-4 shrink-0" aria-hidden />
                    <span>{t('mobile.offline')}</span>
                </div>
            )}
            {updateReady && (
                <div role="alertdialog" aria-labelledby="pwa-update-title"
                    className="fixed inset-x-3 bottom-[calc(4.5rem+env(safe-area-inset-bottom))] z-[70] mx-auto flex max-w-md items-center gap-3 rounded-lg border bg-card p-3 shadow-lg md:bottom-4">
                    <RefreshCw className="size-5 shrink-0 text-primary" aria-hidden />
                    <p id="pwa-update-title" className="flex-1 text-sm">{t('mobile.update_ready')}</p>
                    <Button size="sm" className="min-h-11 md:min-h-9" onClick={applyUpdate}>{t('mobile.reload')}</Button>
                </div>
            )}
        </>
    );
}
