import { create } from 'zustand';
import { persist } from 'zustand/middleware';

type Theme = 'light' | 'dark';
/** What the user chose: a theme, or the one of the operating system. */
export type ThemeMode = Theme | 'system';

interface ThemeState {
    /** The theme on screen now. */
    theme: Theme;
    /** The user's choice; 'system' follows the operating system. */
    mode: ThemeMode;
    setTheme: (theme: Theme) => void;
    setMode: (mode: ThemeMode) => void;
    toggleTheme: () => void;
}

const systemTheme = (): Theme =>
    typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';

const resolve = (mode: ThemeMode): Theme => (mode === 'system' ? systemTheme() : mode);

export const useThemeStore = create<ThemeState>()(
    persist(
        (set, get) => ({
            // Until the user chooses, the operating system's theme.
            theme: systemTheme(),
            mode: 'system',
            setTheme: (theme) => {
                set({ theme, mode: theme });
                updateDocumentClass(theme);
            },
            setMode: (mode) => {
                const theme = resolve(mode);
                set({ mode, theme });
                updateDocumentClass(theme);
            },
            toggleTheme: () => {
                const newTheme = get().theme === 'light' ? 'dark' : 'light';
                set({ theme: newTheme, mode: newTheme });
                updateDocumentClass(newTheme);
            },
        }),
        {
            name: 'theme-storage',
            // Version 0 defaulted to light and stored it on the first visit,
            // chosen or not: a stored light becomes "system" once (a chosen
            // dark stays). A user who wants light whatever the system picks
            // it again.
            version: 1,
            migrate: (persisted, version) => {
                const old = (persisted ?? {}) as Partial<ThemeState>;
                if (version < 1 && (old.mode ?? old.theme ?? 'light') === 'light') {
                    return { ...old, mode: 'system' as ThemeMode, theme: systemTheme() } as ThemeState;
                }
                return old as ThemeState;
            },
            onRehydrateStorage: () => (state) => {
                if (!state) return;
                // Older versions stored only the theme.
                state.setMode(state.mode ?? state.theme);
            },
        }
    )
);

// The theme on screen from the start, whether or not anything was stored.
if (typeof document !== 'undefined') updateDocumentClass(useThemeStore.getState().theme);

// Following the system: a change of the operating system's theme applies at once.
if (typeof window !== 'undefined' && window.matchMedia) {
    window.matchMedia('(prefers-color-scheme: dark)').addEventListener?.('change', () => {
        const { mode } = useThemeStore.getState();
        if (mode !== 'system') return;
        const theme = systemTheme();
        useThemeStore.setState({ theme });
        updateDocumentClass(theme);
    });
}

// Paper is white: a page printed from the dark theme is printed in the light one.
if (typeof window !== 'undefined') {
    window.addEventListener('beforeprint', () => updateDocumentClass('light'));
    window.addEventListener('afterprint', () => updateDocumentClass(useThemeStore.getState().theme));
}

function updateDocumentClass(theme: Theme) {
    const root = document.documentElement;
    if (theme === 'dark') {
        root.classList.add('dark');
    } else {
        root.classList.remove('dark');
    }
}
