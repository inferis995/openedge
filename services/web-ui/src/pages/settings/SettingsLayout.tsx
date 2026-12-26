import { Suspense, useEffect } from 'react';
import { Link, Navigate, Outlet, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { cn } from '@/lib/utils';
import {
    allSettingsItems, findSettingsItem, scopeAllows, settingsLanding, SETTINGS_ROOT,
} from '@/components/layout/navigation';
import { useNavigation } from '@/hooks/useNavigation';
import { PageErrorBoundary } from '@/components/ErrorBoundary';
import PageLoading from '@/components/PageLoading';
import { SettingsAreaProvider } from '@/components/settings/SettingsPageHeader';

/**
 * Impostazioni: every setting of the product in one place, its own menu on
 * the left (a scrolling row of sections on a phone), the open entry on the
 * right. An entry the user's role or the organization's modules do not allow
 * goes back to the first one they may open.
 */
export default function SettingsLayout() {
    const { t } = useTranslation();
    const { pathname } = useLocation();
    const { settings, access, pageGate } = useNavigation();

    // On a phone the menu is one scrolling row: bring the open entry into view.
    useEffect(() => {
        document.querySelector('[data-settings-nav] [aria-current="page"]')?.scrollIntoView?.({ block: 'nearest', inline: 'center' });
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
            <nav data-settings-nav aria-label={t('nav.settings')}
                className="-mx-4 min-w-0 px-4 lg:sticky lg:top-0 lg:mx-0 lg:max-h-[calc(100vh-8rem)] lg:overflow-y-auto lg:px-0 [scrollbar-width:thin]">
                <h2 className="mb-2 hidden px-3 text-base font-semibold tracking-tight lg:block">{t('nav.settings')}</h2>
                {/* Two levels, told apart by weight and not by icons: the
                    section is a quiet label, its entries the links (the
                    section's icon used to repeat on its first entry). */}
                <ul className="flex gap-1 overflow-x-auto pb-2 lg:flex-col lg:overflow-visible lg:pb-0 [scrollbar-width:none]">
                    {settings.map((section, si) => (
                        <li key={section.key} className="contents lg:block">
                            <p className={cn('hidden px-3 pb-1 text-xs font-medium text-muted-foreground lg:block', si > 0 && 'pt-4')}>
                                {t(section.key)}
                            </p>
                            <ul className="contents lg:block lg:space-y-px">
                                {section.items.map((item) => {
                                    const active = item.path === hit.item.path;
                                    return (
                                        <li key={item.path} className="shrink-0">
                                            <Link to={item.path} aria-current={active ? 'page' : undefined}
                                                className={cn(
                                                    'flex items-center gap-2.5 whitespace-nowrap rounded-md px-3 py-1.5 text-sm transition-colors lg:whitespace-normal',
                                                    active
                                                        ? 'bg-muted font-medium text-foreground'
                                                        : 'text-muted-foreground hover:bg-muted/60 hover:text-foreground',
                                                )}>
                                                <item.icon className={cn('size-4 shrink-0', active ? 'text-foreground' : 'text-muted-foreground/80')} aria-hidden />
                                                <span>{t(item.key)}</span>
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
