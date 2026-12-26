import { render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, describe, expect, it, vi } from 'vitest';
import i18n from '@/i18n';
import { assessmentApi, type Assessment, type Delta } from '@/api/assessment';
import { DeltaTab } from './DeltaTab';

afterEach(() => vi.restoreAllMocks());

const show = async (d: unknown) => {
    await i18n.changeLanguage('en');
    vi.spyOn(assessmentApi, 'delta').mockResolvedValue(d as Delta);
    render(<QueryClientProvider client={new QueryClient()}><DeltaTab org={2} a={{ id: 9 } as Assessment} /></QueryClientProvider>);
};
const base = { previous_id: 7, previous_number: 'VA-2025-001', before: 48, after: 44, change: -4, gaps_before: 5, gaps_after: 6 };

describe('DeltaTab', () => {
    // The server sends null, not [], for a list with nothing in it.
    it('shows the figures when nothing improved or got worse', async () => {
        await show({ ...base, domains: null, improved: null, worsened: null });
        expect(await screen.findByText('-4')).toBeInTheDocument();
        expect(screen.queryByRole('table')).not.toBeInTheDocument();
    });

    it('lists what changed, with the levels when the word stayed the same', async () => {
        const text = { it: 'Inventario', en: 'Inventory' };
        await show({ ...base, domains: [{ framework: 'q', domain: 'a', name: text, before: 40, after: 70, change: 30 }], worsened: null,
            improved: [{ framework: 'q', question_id: 'Q-1', text, before: 'partial', after: 'partial', change: 0.2 }] });
        expect(await screen.findByText('+30')).toBeInTheDocument();
        expect(screen.getByText('Q-1')).toBeInTheDocument();
        expect(screen.getByText(/, \+1 level/)).toBeInTheDocument();
    });
});
