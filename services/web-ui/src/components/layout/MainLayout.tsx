import { useState } from 'react';
import Sidebar from './Sidebar';
import Header from './Header';
import UpdateNotificationBanner from './UpdateNotificationBanner';
import QuickSearch from './QuickSearch';
import BottomNav from './BottomNav';
import PlantScopeNotice from './PlantScopeNotice';
import ConfirmHost from '@/components/ConfirmHost';
import SignatureDialog from '@/components/compliance/SignatureDialog';
import { Toaster } from 'sonner';
import { useTranslation } from 'react-i18next';
import { useThemeStore } from '@/stores/useThemeStore';

interface MainLayoutProps {
    children: React.ReactNode;
}

/**
 * The application shell.
 *
 * The drawer state lives here because this is the only place that renders both
 * the button that opens it and the panel that opens: a store for it would make
 * a piece of ephemeral layout state reachable — and settable — from anywhere.
 */
const MainLayout = ({ children }: MainLayoutProps) => {
    const [navOpen, setNavOpen] = useState(false);
    const { t } = useTranslation();
    const theme = useThemeStore((s) => s.theme);

    return (
        <div className="flex h-screen bg-background print:block print:h-auto print:bg-transparent">
            {/* Keyboard users skip the menu with the first Tab. */}
            <a href="#main-content"
                className="sr-only focus:not-sr-only focus:fixed focus:left-3 focus:top-3 focus:z-[100] focus:rounded-md focus:bg-background focus:px-3 focus:py-2 focus:text-sm focus:shadow-md">
                {t('shell.skip_to_content')}
            </a>
            <Sidebar mobileOpen={navOpen} onMobileClose={() => setNavOpen(false)} />
            {/* min-w-0 is what stops a wide table from pushing the whole shell
                sideways: without it a flex child refuses to shrink below its
                content, and the page scrolls horizontally instead of the table. */}
            <div className="flex-1 flex flex-col overflow-hidden min-w-0 print:block print:overflow-visible">
                <Header onMenuClick={() => setNavOpen(true)} />
                <UpdateNotificationBanner />
                {/* On a phone the bottom bar covers the last 56px (and the
                    home indicator): the page scrolls clear of it. */}
                <main id="main-content" tabIndex={-1} className="outline-none flex-1 overflow-auto print:overflow-visible px-4 pt-4 pb-[calc(5rem+env(safe-area-inset-bottom))] scroll-pb-[calc(5rem+env(safe-area-inset-bottom))] md:px-6 md:py-5 md:scroll-pb-0">
                    <div className="mx-auto max-w-[104rem]">
                        <PlantScopeNotice />
                        {children}
                    </div>
                </main>
            </div>
            <BottomNav onMenuClick={() => setNavOpen(true)} />
            {/* Toasts: one place, one style, in the theme of the page. */}
            <Toaster position="top-right" closeButton theme={theme} className="oe-toaster" />
            <QuickSearch />
            <ConfirmHost />
            <SignatureDialog />
        </div>
    );
};

export default MainLayout;
