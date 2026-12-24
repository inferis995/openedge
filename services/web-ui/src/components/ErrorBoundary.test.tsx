import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Link, MemoryRouter, Outlet, Route, Routes, useLocation } from 'react-router-dom';
import i18n from '@/i18n';
import { PageErrorBoundary } from './ErrorBoundary';

let broken = true;
const Broken = () => {
    if (broken) throw new Error('cannot read x of undefined');
    return <p>mended page</p>;
};

const Shell = ({ retryEvery }: { retryEvery?: number }) => (
    <>
        <nav><Link to="/ok">other page</Link></nav>
        <PageErrorBoundary resetKey={useLocation().pathname} retryEvery={retryEvery}><Outlet /></PageErrorBoundary>
    </>
);

const open = (retryEvery?: number) => render(
    <MemoryRouter initialEntries={['/broken']}>
        <Routes>
            <Route element={<Shell retryEvery={retryEvery} />}>
                <Route path="/broken" element={<Broken />} />
                <Route path="/ok" element={<p>working page</p>} />
            </Route>
        </Routes>
    </MemoryRouter>,
);

describe('a page that breaks', () => {
    beforeEach(async () => {
        broken = true;
        vi.spyOn(console, 'error').mockImplementation(() => {});
        await i18n.changeLanguage('en');
    });
    afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); });

    it('leaves the menu, and another page opens from it', () => {
        open();
        expect(screen.getByRole('alert').textContent).toContain('This page cannot be shown');
        fireEvent.click(screen.getByText('other page'));
        expect(screen.getByText('working page')).toBeTruthy();
        expect(screen.queryByRole('alert')).toBeNull();
    });

    it('can be tried again', () => {
        open();
        fireEvent.click(screen.getByText('Retry'));
        expect(screen.getByRole('alert')).toBeTruthy();
        broken = false;
        fireEvent.click(screen.getByText('Retry'));
        expect(screen.getByText('mended page')).toBeTruthy();
    });

    it('tries again by itself on a wall display', () => {
        vi.useFakeTimers();
        open(30_000);
        act(() => { vi.advanceTimersByTime(31_000); });
        expect(screen.getByRole('alert')).toBeTruthy(); // still broken: once more later
        broken = false;
        act(() => { vi.advanceTimersByTime(31_000); });
        expect(screen.getByText('mended page')).toBeTruthy();
    });

    it('is explained in both languages', async () => {
        await i18n.changeLanguage('it');
        open();
        expect(screen.getByRole('alert').textContent).toContain('Questa pagina non può essere mostrata');
    });
});
