/// <reference types="vitest/globals" />
import '@testing-library/jest-dom'

// Silence ECharts errors in test environment (canvas not available)
vi.mock('echarts-for-react', () => ({
    default: vi.fn(() => null),
}))

// Mock ResizeObserver (not available in jsdom)
global.ResizeObserver = vi.fn().mockImplementation(() => ({
    observe: vi.fn(),
    unobserve: vi.fn(),
    disconnect: vi.fn(),
}))

// Mock matchMedia
Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
    })),
})

// The application waits for its strings before it draws (main.tsx); a test that
// imports them finds both languages loaded.
vi.mock('@/i18n', async (importOriginal) => {
    const mod = await importOriginal<typeof import('@/i18n')>()
    await mod.i18nReady
    await mod.default.loadLanguages(['en', 'it'])
    return mod
})
