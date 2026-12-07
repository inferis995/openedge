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
            theme: 'light',
            mode: 'light',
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
            onRehydrateStorage: () => (state) => {
                if (!state) return;
                // Older versions stored only the theme.
                state.setMode(state.mode ?? state.theme);
            },
        }
    )
);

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

function updateDocumentClass(theme: Theme) {
    const root = document.documentElement;
    if (theme === 'dark') {
        root.classList.add('dark');
    } else {
        root.classList.remove('dark');
    }
}
