import { Suspense, useEffect } from 'react';
import { Link, Navigate, Outlet, useLocation, useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { cn } from '@/lib/utils';
import {
    allSettingsItems, findSettingsItem, scopeAllows, settingsLanding, SETTINGS_ROOT,
} from '@/components/layout/navigation';
import { useNavigation } from '@/hooks/useNavigation';
import { PageErrorBoundary } from '@/components/ErrorBoundary';
import PageLoading from '@/components/PageLoading';
import { NativeSelect } from '@/components/ui/native-select';
import { SettingsAreaProvider } from '@/components/settings/SettingsPageHeader';

/**
 * Impostazioni: every setting of the product in one place, its own menu on
 * the left (a list to pick from on a phone), the open entry on the right. An
 * entry the user's role or the organization's modules do not allow goes back
 * to the first one they may open.
 */
export default function SettingsLayout() {
    const { t } = useTranslation();
    const { pathname } = useLocation();
    const navigate = useNavigate();
    const { settings, access, pageGate } = useNavigation();

    // The menu is longer than the window: bring the open entry into view.
    useEffect(() => {
        document.querySelector('[data-settings-nav] [aria-current="page"]')?.scrollIntoView?.({ block: 'nearest' });
    }, [pathname]);

    const hit = findSettingsItem(settings, pathname);
    if (!hit) {
        const known = allSettingsItems().find((i) => i.path === pathname.replace(/\/+$/, ''));
        // A real entry this user may not open (role, module): to their first one.
        if (known && (!scopeAllows(known.scope, access) || (pageGate && !pageGate(known.path)))) {
            const landing = settingsLanding(settings, SETTINGS_ROOT);
            return <Navigate to={landing ?? '/'} replace />;
        }
        const landing = settingsLanding(settings, pathname);
        return <Navigate to={landing ?? '/'} replace />;
    }

    return (
        <div className="grid gap-6 lg:grid-cols-[224px_minmax(0,1fr)] lg:items-start lg:gap-10">
            {/* Forty entries in a strip to push sideways cannot be found with a
                thumb: on a phone the menu is the phone's own list. */}
            <div className="lg:hidden">
                <NativeSelect aria-label={t('nav.settings')} className="w-full" value={hit.item.path} onChange={(e) => navigate(e.target.value)}>
                    {settings.map((section) => (
                        <optgroup key={section.key} label={t(section.key)}>
                            {section.items.map((item) => <option key={item.path} value={item.path}>{t(item.key)}</option>)}
                        </optgroup>
                    ))}
                </NativeSelect>
            </div>
            <nav data-settings-nav aria-label={t('nav.settings')}
                className="hidden min-w-0 lg:sticky lg:top-0 lg:block lg:max-h-[calc(100vh-8rem)] lg:overflow-y-auto [scrollbar-width:thin]">
                <h2 className="mb-3 px-3 text-base font-semibold">{t('nav.settings')}</h2>
                {/* Two levels told apart by weight: icons would only repeat
                    those of the main menu beside it. */}
                <ul className="space-y-4">
                    {settings.map((section) => (
                        <li key={section.key}>
                            <p className="px-3 pb-1 text-sm font-semibold">{t(section.key)}</p>
                            <ul className="space-y-px">
                                {section.items.map((item) => {
                                    const active = item.path === hit.item.path;
                                    return (
                                        <li key={item.path}>
                                            <Link to={item.path} aria-current={active ? 'page' : undefined}
                                                className={cn('block rounded-md px-3 py-1 text-sm transition-colors focus-visible:-outline-offset-2',
                                                    active ? 'bg-primary/10 font-medium text-foreground' : 'text-muted-foreground hover:bg-muted hover:text-foreground')}>
                                                {t(item.key)}
                                            </Link>
                                        </li>
                                    );
                                })}
                            </ul>
                        </li>
                    ))}
                </ul>
            </nav>
            {/* One width and one rhythm for every entry: forms read at a
                comfortable line length, tables still get the room. */}
            <div className="min-w-0 max-w-6xl space-y-6" data-settings-content>
                <SettingsAreaProvider>
                    <PageErrorBoundary resetKey={pathname}>
                        <Suspense fallback={<PageLoading />}>
                            <Outlet />
                        </Suspense>
                    </PageErrorBoundary>
                </SettingsAreaProvider>
            </div>
        </div>
    );
}
