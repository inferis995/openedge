import { useEffect } from 'react';
import { useLocation } from 'react-router-dom';
import { organizationsApi } from '@/api/organizations';
import { isPlatformPath } from '@/components/layout/navigation';
import { useAuthStore } from '@/stores/useAuthStore';
import { contrast, hexToHsl, hslToken, luminance, readableOn, type HSL } from '@/lib/color';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useThemeStore } from '@/stores/useThemeStore';

// The colour an organization picks for itself (theme_color) takes the place
// of the product's blue: buttons, links, the mark of what is selected. The
// signal colours (alarms, states) never change with it.
//
// Three uses, three needs: as a background (--primary) the colour is used as
// it is and the text on it turns black or white; as text (--primary-text) and
// as the mark in the dark menu (--sidebar-primary) it moves along its own hue
// until it can be read. Black and white swap with the theme: a white button
// on a white panel is no button.
const PANEL: Record<'light' | 'dark', HSL> = { light: [160, 7, 93], dark: [203, 12, 15] }; // --background by day, --card by night
const MENU: HSL = [203, 16, 17];
const TOKENS = ['--primary', '--primary-foreground', '--primary-text', '--ring', '--sidebar-primary'];

function applyOrgAccent(themeColor: string | undefined, dark: boolean) {
    const root = document.documentElement.style;
    // Always reset first: a theme switch must never inherit the other theme's.
    TOKENS.forEach((k) => root.removeProperty(k));
    let c = themeColor ? hexToHsl(themeColor) : null;
    if (!c) return;
    const lum = luminance(c);
    if (lum < 0.03 || lum > 0.92) c = dark ? [0, 0, 100] : [0, 0, 6];
    const text = readableOn(c, PANEL[dark ? 'dark' : 'light']);
    root.setProperty('--primary', hslToken(c));
    root.setProperty('--primary-foreground', contrast(c, [0, 0, 100]) >= contrast(c, [200, 20, 8]) ? '0 0% 100%' : '200 20% 8%');
    root.setProperty('--primary-text', hslToken(text));
    root.setProperty('--ring', hslToken(text));
    root.setProperty('--sidebar-primary', hslToken(readableOn(c, MENU)));
}

const THEME_CACHE_KEY = 'oe-org-themes-v1';

function cachedTheme(orgId: number): string | undefined {
    try {
        const all = JSON.parse(localStorage.getItem(THEME_CACHE_KEY) || '{}');
        const v = all[String(orgId)];
        return typeof v === 'string' && v ? v : undefined;
    } catch {
        return undefined;
    }
}

function storeTheme(orgId: number, color: string | undefined) {
    try {
        const all = JSON.parse(localStorage.getItem(THEME_CACHE_KEY) || '{}');
        if (color) all[String(orgId)] = color;
        else delete all[String(orgId)];
        localStorage.setItem(THEME_CACHE_KEY, JSON.stringify(all));
    } catch {
        /* storage unavailable: API remains the source of truth */
    }
}

// The organization whose colour should be on screen now (null: the
// product's). An answer about any other — a slow response for the
// organization the user just left — is dropped instead of painted.
let wanted: number | null = null;

export function refreshOrgAccent(orgId: number, dark: boolean) {
    return organizationsApi
        .get(orgId)
        .then((org) => {
            storeTheme(orgId, org.theme_color);
            if (wanted === orgId) applyOrgAccent(org.theme_color, dark);
        })
        .catch(() => {
            if (wanted === orgId) applyOrgAccent(cachedTheme(orgId), dark);
        });
}

export function useOrgTheme() {
    const selectedOrgId = useNavigationStore((s) => s.selectedOrgId);
    const theme = useThemeStore((s) => s.theme);
    const isGlobalAdmin = useAuthStore((s) => s.user?.role === 'admin' && !s.user?.org_id);
    const { pathname } = useLocation();
    const dark = theme === 'dark';
    // A global admin always has an organization selected (the first one, if
    // none was picked), so the selection alone does not mean "inside a
    // tenant": on the platform's own pages they get the product's colours.
    const orgId = selectedOrgId && !(isGlobalAdmin && isPlatformPath(pathname)) ? selectedOrgId : null;

    useEffect(() => {
        wanted = orgId;
        if (!orgId) {
            applyOrgAccent(undefined, dark);
            return;
        }
        // Instant: cached color first (no flash), API confirms right after.
        // Again on a light/dark switch: black and white invert with it.
        applyOrgAccent(cachedTheme(orgId), dark);
        refreshOrgAccent(orgId, dark);
    }, [orgId, dark]);
}
