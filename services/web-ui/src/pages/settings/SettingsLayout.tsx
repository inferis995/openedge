import { useEffect } from 'react';
import { Link, Navigate, Outlet, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { cn } from '@/lib/utils';
import {
    allSettingsItems, findSettingsItem, scopeAllows, settingsLanding, SETTINGS_ROOT,
} from '@/components/layout/navigation';
import { useNavigation } from '@/hooks/useNavigation';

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
        <div className="grid gap-6 lg:grid-cols-[240px_minmax(0,1fr)] lg:items-start">
            <nav data-settings-nav aria-label={t('nav.settings')}
                className="-mx-4 min-w-0 px-4 lg:sticky lg:top-0 lg:mx-0 lg:max-h-[calc(100vh-8rem)] lg:overflow-y-auto lg:px-0 [scrollbar-width:thin]">
                <h2 className="mb-3 hidden px-3 text-lg font-semibold tracking-tight lg:block">{t('nav.settings')}</h2>
                <ul className="flex gap-1 overflow-x-auto pb-2 lg:flex-col lg:overflow-visible lg:pb-0 [scrollbar-width:none]">
                    {settings.map((section, si) => (
                        <li key={section.key} className="contents lg:block">
                            <p className={cn('hidden items-center gap-2 px-3 pb-1 text-xs font-semibold uppercase tracking-wider text-muted-foreground lg:flex', si > 0 && 'pt-4')}>
                                <section.icon className="size-3.5" aria-hidden /> {t(section.key)}
                            </p>
                            <ul className="contents lg:block lg:space-y-0.5">
                                {section.items.map((item) => {
                                    const active = item.path === hit.item.path;
                                    return (
                                        <li key={item.path} className="shrink-0">
                                            <Link to={item.path} aria-current={active ? 'page' : undefined}
                                                className={cn(
                                                    'flex items-center gap-2.5 whitespace-nowrap rounded-lg border px-3 py-2 text-sm font-medium transition-colors lg:whitespace-normal',
                                                    active
                                                        ? 'border-border bg-card text-foreground shadow-xs'
                                                        : 'border-transparent text-muted-foreground hover:bg-muted hover:text-foreground',
                                                )}>
                                                <item.icon className="size-4 shrink-0" aria-hidden />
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
            <div className="min-w-0 space-y-6">
                <Outlet />
            </div>
        </div>
    );
}
