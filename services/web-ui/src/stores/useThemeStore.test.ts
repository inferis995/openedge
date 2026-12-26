import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The operating system's theme, and the listener the store registers on it.
let osDark = true;
let onChange: (() => void) | undefined;

beforeEach(() => {
    vi.resetModules();
    localStorage.clear();
    document.documentElement.classList.remove('dark');
    osDark = true;
    onChange = undefined;
    window.matchMedia = vi.fn().mockImplementation((query: string) => ({
        get matches() { return osDark; },
        media: query,
        addEventListener: (_: string, cb: () => void) => { onChange = cb; },
        removeEventListener: vi.fn(),
    })) as unknown as typeof window.matchMedia;
});

afterEach(() => localStorage.clear());

const load = async () => (await import('./useThemeStore')).useThemeStore;

describe('theme', () => {
    it('follows the operating system until the user chooses, and its changes', async () => {
        const store = await load();
        expect(store.getState().mode).toBe('system');
        expect(store.getState().theme).toBe('dark');
        expect(document.documentElement.classList.contains('dark')).toBe(true);
        osDark = false;
        onChange?.();
        expect(store.getState().theme).toBe('light');
        expect(document.documentElement.classList.contains('dark')).toBe(false);
        // A choice holds against the system.
        store.getState().setMode('dark');
        osDark = false;
        onChange?.();
        expect(store.getState().theme).toBe('dark');
    });

    it('turns the light stored by default into "system", and keeps a chosen dark', async () => {
        localStorage.setItem('theme-storage', JSON.stringify({ state: { theme: 'light', mode: 'light' }, version: 0 }));
        let store = await load();
        await store.persist.rehydrate();
        expect(store.getState().mode).toBe('system');
        expect(store.getState().theme).toBe('dark');

        vi.resetModules();
        osDark = false;
        localStorage.setItem('theme-storage', JSON.stringify({ state: { theme: 'dark', mode: 'dark' }, version: 0 }));
        store = await load();
        await store.persist.rehydrate();
        expect(store.getState().mode).toBe('dark');
        expect(store.getState().theme).toBe('dark');
    });
});

describe('printing', () => {
    it('prints in the light theme and goes back to the dark one', async () => {
        (await load()).getState().setTheme('dark');
        window.dispatchEvent(new Event('beforeprint'));
        expect(document.documentElement.classList.contains('dark')).toBe(false);
        window.dispatchEvent(new Event('afterprint'));
        expect(document.documentElement.classList.contains('dark')).toBe(true);
    });
});
