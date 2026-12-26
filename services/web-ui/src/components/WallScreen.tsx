import { useEffect, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';

import { X } from '@/components/icons';
import { Logo } from '@/components/Logo';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

/**
 * A screen on a wall of the plant: no menu, read from five metres. The bar says
 * what it shows and what time it is, so that a screen that froze gives itself
 * away; the way out is there, but quiet.
 */
export function WallScreen({ title, night, exitTo, aside, children }: {
    title: string;
    /** Dark colours, whatever the theme of the app. */
    night: boolean;
    exitTo: string;
    aside?: ReactNode;
    children: ReactNode;
}) {
    const { t, i18n } = useTranslation();
    const [now, setNow] = useState(() => new Date());
    useEffect(() => {
        const id = setInterval(() => setNow(new Date()), 1000);
        return () => clearInterval(id);
    }, []);
    return (
        <div className={cn('plant-screen min-h-screen lg:h-screen flex flex-col bg-background text-foreground', night ? 'dark' : 'light')}>
            <header className="flex flex-wrap items-center gap-x-6 gap-y-2 border-b bg-card px-4 py-3 lg:px-8">
                <Logo markClassName="text-primary" />
                <h1 className="text-lg text-muted-foreground lg:text-xl">{title}</h1>
                <div className="ml-auto flex items-center gap-4 lg:gap-6">
                    {aside}
                    <time className="text-xl font-semibold lg:text-2xl">{now.toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' })}</time>
                    <Button asChild variant="ghost" size="icon"><Link to={exitTo} aria-label={t('common.close')} title={t('common.close')}><X size={20} /></Link></Button>
                </div>
            </header>
            <main className="flex min-h-0 flex-1 flex-col p-4 lg:p-8">{children}</main>
        </div>
    );
}
