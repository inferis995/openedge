import { Link, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Bell, FolderTree, Home, Menu, Star } from '@/components/icons';
import { isActivePath } from '@/components/layout/navigation';
import { useUnackedAlarmCount } from '@/hooks/useNavigation';
import { cn } from '@/lib/utils';

/**
 * The phone's navigation: the four places an operator goes to most, in reach
 * of the thumb, and the full menu (the drawer) behind the fifth. Hidden from
 * md upwards, where the sidebar is part of the layout.
 */
export default function BottomNav({ onMenuClick }: { onMenuClick: () => void }) {
    const { t } = useTranslation();
    const { pathname } = useLocation();
    // Unacknowledged alarms, for the badge: the same count as the sidebar and the header bell.
    const active = useUnackedAlarmCount();
    const items = [
        { to: '/m', label: t('mobile.nav.home'), icon: Home },
        { to: '/alarms', label: t('mobile.nav.alarms'), icon: Bell, badge: active },
        { to: '/favorites', label: t('mobile.nav.favorites'), icon: Star },
        { to: '/uns', label: t('mobile.nav.plant'), icon: FolderTree },
    ];
    return (
        <nav aria-label={t('mobile.nav.label')}
            className="md:hidden print:hidden fixed inset-x-0 bottom-0 z-50 border-t bg-card pb-[env(safe-area-inset-bottom)]">
            <ul className="grid grid-cols-5">
                {items.map(({ to, label, icon: Icon, badge }) => {
                    const on = isActivePath(to, pathname);
                    return (
                        <li key={to}>
                            <Link to={to} aria-current={on ? 'page' : undefined}
                                className={cn('relative flex min-h-14 flex-col items-center justify-center gap-0.5 text-xs font-medium',
                                    on ? 'text-foreground before:absolute before:inset-x-3 before:top-0 before:h-[3px] before:bg-primary' : 'text-muted-foreground')}>
                                <span className="relative">
                                    <Icon className={cn('size-6', on && 'text-primary')} aria-hidden />
                                    {!!badge && (
                                        <>
                                            <span aria-hidden className="absolute -right-3 -top-1.5 min-w-5 rounded-sm bg-destructive px-1 text-center text-xs font-semibold leading-[1.125rem] text-white">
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
                    <button type="button" onClick={onMenuClick} aria-haspopup="dialog"
                        className="flex min-h-14 w-full flex-col items-center justify-center gap-0.5 text-xs font-medium text-muted-foreground">
                        <Menu className="size-6" aria-hidden />
                        <span>{t('mobile.nav.menu')}</span>
                    </button>
                </li>
            </ul>
        </nav>
    );
}
