import { useState } from 'react';
import { Button } from '@/components/ui/button';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';

const STORAGE_KEY = 'openedge_cookie_consent';

// Storage can be blocked (private window, strict settings); the banner must
// still render and close rather than throw.
function readConsent(): string | null {
    try {
        return localStorage.getItem(STORAGE_KEY);
    } catch {
        return null;
    }
}

function saveConsent(v: string) {
    try {
        localStorage.setItem(STORAGE_KEY, v);
    } catch {
        // Closes for this visit only.
    }
}

export function CookieBanner() {
    const [visible, setVisible] = useState(() => !readConsent());
    const { t } = useTranslation();

    const accept = () => {
        saveConsent('accepted');
        setVisible(false);
    };

    const decline = () => {
        saveConsent('declined');
        setVisible(false);
    };

    if (!visible) return null;

    return (
        // On a phone it sits above the bottom navigation, which stays usable.
        <div className="fixed bottom-[calc(3.5rem+env(safe-area-inset-bottom))] md:bottom-0 left-0 right-0 z-50 border-t border-input bg-card">
            <div className="mx-auto max-w-6xl flex flex-col sm:flex-row items-start sm:items-center gap-x-6 gap-y-3 px-4 py-3">
                <p className="flex-1 text-sm">
                    {t('cookies.text')}{' '}
                    <Link to="/privacy" className="text-primary underline underline-offset-4">{t('cookies.privacy')}</Link>{', '}
                    <Link to="/terms" className="text-primary underline underline-offset-4">{t('cookies.terms')}</Link>
                </p>
                <div className="flex gap-2 shrink-0">
                    <Button size="sm" variant="outline" className="min-h-11 md:min-h-0" onClick={decline}>{t('cookies.decline')}</Button>
                    <Button size="sm" className="min-h-11 md:min-h-0" onClick={accept}>{t('cookies.accept')}</Button>
                </div>
            </div>
        </div>
    );
}
