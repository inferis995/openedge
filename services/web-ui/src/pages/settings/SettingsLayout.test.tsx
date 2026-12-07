import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';
import i18n from '@/i18n';
import SettingsLayout from './SettingsLayout';
import { LegacySystemRedirect } from './sections';
import { ErrorState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { useAuthStore } from '@/stores/useAuthStore';

function Where() {
    const { pathname } = useLocation();
    return <p data-testid="where">{pathname}</p>;
}

function wrap(path: string) {
    return render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false, enabled: false } } })}>
            <MemoryRouter initialEntries={[path]}>
                <Routes>
                    <Route path="/settings" element={<SettingsLayout />}>
                        <Route path="*" element={<Where />} />
                        <Route index element={<Where />} />
                    </Route>
                    <Route path="/system" element={<LegacySystemRedirect />} />
                    <Route path="*" element={<Where />} />
                </Routes>
            </MemoryRouter>
        </QueryClientProvider>,
    );
}

const as = (role: 'admin' | 'user', org_id: number | null) =>
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'u', role, full_name: 'U', org_id } });

describe('settings area', () => {
    afterEach(() => useAuthStore.setState({ token: null, user: null }));

    it('opens the first entry the user may open', async () => {
        await i18n.changeLanguage('it');
        as('admin', null);
        wrap('/settings');
        expect((await screen.findByTestId('where')).textContent).toBe('/settings/organization');
    });

    it('sends a user away from a platform entry they may not open', async () => {
        as('admin', 3);
        wrap('/settings/system/backup');
        expect((await screen.findByTestId('where')).textContent).toBe('/settings/organization');
    });

    it('shows a plain user only what concerns them', async () => {
        as('user', 3);
        wrap('/settings/notifications/escalation');
        expect(await screen.findByRole('link', { name: 'Escalation e reperibilità' })).toBeTruthy();
        expect(screen.queryByRole('link', { name: 'Utenti' })).toBeNull();
        expect(screen.queryByRole('link', { name: 'Backup' })).toBeNull();
    });

    it('keeps the old system addresses working', async () => {
        as('admin', null);
        wrap('/system?tab=backup');
        expect((await screen.findByTestId('where')).textContent).toBe('/settings/system/backup');
    });
});

describe('page building blocks', () => {
    it('says what failed and retries', async () => {
        await i18n.changeLanguage('en');
        const retry = vi.fn();
        render(<ErrorState error={new Error('boom')} onRetry={retry} />);
        expect(screen.getByRole('alert').textContent).toContain('boom');
        fireEvent.click(screen.getByRole('button', { name: /try again/i }));
        expect(retry).toHaveBeenCalled();
    });

    it('draws one h1 with the actions beside it', () => {
        render(<MemoryRouter><PageHeader title="Gateway" description="PLC" actions={<button type="button">Add</button>} /></MemoryRouter>);
        expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Gateway');
        expect(screen.getByRole('button', { name: 'Add' })).toBeTruthy();
    });
});
