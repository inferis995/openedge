import { Link, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { Bell, FolderTree, Home, Menu, Star } from 'lucide-react';
import { alarmsApi } from '@/api/alarms';
import { isActivePath } from '@/components/layout/navigation';
import { useAuthStore } from '@/stores/useAuthStore';
import { cn } from '@/lib/utils';

/**
 * The phone's navigation: the four places an operator goes to most, in reach
 * of the thumb, and the full menu (the drawer) behind the fifth. Hidden from
 * md upwards, where the sidebar is part of the layout.
 */
export default function BottomNav({ onMenuClick }: { onMenuClick: () => void }) {
    const { t } = useTranslation();
    const { pathname } = useLocation();
    const token = useAuthStore((s) => s.token);
    // Unacknowledged alarms, for the badge. The alarm page polls the same list.
    const { data: active } = useQuery({
        queryKey: ['alarms-active-count'],
        queryFn: alarmsApi.getActiveAlarms,
        enabled: !!token,
        refetchInterval: 30_000,
        select: (list) => list.filter((a) => a.status === 'ACTIVE').length,
    });
    const items = [
        { to: '/m', label: t('mobile.nav.home'), icon: Home },
        { to: '/alarms', label: t('mobile.nav.alarms'), icon: Bell, badge: active },
        { to: '/favorites', label: t('mobile.nav.favorites'), icon: Star },
        { to: '/uns', label: t('mobile.nav.plant'), icon: FolderTree },
    ];
    return (
        <nav aria-label={t('mobile.nav.label')}
            className="md:hidden fixed inset-x-0 bottom-0 z-50 border-t bg-background/95 backdrop-blur supports-[backdrop-filter]:bg-background/80 pb-[env(safe-area-inset-bottom)]">
            <ul className="grid grid-cols-5">
                {items.map(({ to, label, icon: Icon, badge }) => {
                    const on = isActivePath(to, pathname);
                    return (
                        <li key={to}>
                            <Link to={to} aria-current={on ? 'page' : undefined}
                                className={cn('relative flex min-h-14 flex-col items-center justify-center gap-0.5 text-[11px] font-medium',
                                    on ? 'text-foreground' : 'text-muted-foreground')}>
                                <span className="relative">
                                    <Icon className={cn('size-6', on && 'stroke-[2.5]')} aria-hidden />
                                    {!!badge && (
                                        <>
                                            <span aria-hidden className="absolute -right-2.5 -top-1.5 min-w-5 rounded-full bg-red-700 px-1 text-center text-[10px] leading-5 text-white">
                                                {badge > 99 ? '99+' : badge}
                                            </span>
                                            <span className="sr-only">{t('mobile.nav.unacked', { count: badge })}</span>
                                        </>
                                    )}
                                </span>
                                <span>{label}</span>
                            </Link>
                        </li>
                    );
                })}
                <li>
                    <button type="button" onClick={onMenuClick}
                        className="flex min-h-14 w-full flex-col items-center justify-center gap-0.5 text-[11px] font-medium text-muted-foreground">
                        <Menu className="size-6" aria-hidden />
                        <span>{t('mobile.nav.menu')}</span>
                    </button>
                </li>
            </ul>
        </nav>
    );
}
