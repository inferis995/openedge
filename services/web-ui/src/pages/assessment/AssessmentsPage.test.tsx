import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { assessmentApi, type Assessment, type EntityType, type FrameworkSummary } from '@/api/assessment';
import { organizationsApi } from '@/api/organizations';
import { useAuthStore } from '@/stores/useAuthStore';
import AssessmentsPage from './AssessmentsPage';

vi.mock('echarts-for-react', () => ({ default: () => null }));

const text = (s: string) => ({ it: s, en: s });
const frameworks: FrameworkSummary[] = [
    { key: 'quickcheck', version: '2026.1', name: text('Quick check'), description: text(''), zone_scoped: false, notes: text(''), sources: [], domains: [], questions: 24, uncertain: 0, custom: 0 },
    { key: 'acn_base', version: '2026.1', name: text('ACN baseline'), description: text(''), zone_scoped: false, notes: text(''), sources: [], domains: [], questions: 116, uncertain: 0, custom: 0,
        by_entity: { important: 87, essential: 116 } },
];

function mockApi(entity?: EntityType) {
    vi.spyOn(organizationsApi, 'getAll').mockResolvedValue([]);
    vi.spyOn(assessmentApi, 'me').mockResolvedValue({ role: 'admin', global_admin: false, home_org_id: 2, org_id: 2, writer: true,
        organizations: [{ id: 2, name: 'Acme' }], assigned: [], entity_type: entity });
    vi.spyOn(assessmentApi, 'list').mockResolvedValue([]);
    vi.spyOn(assessmentApi, 'dashboard').mockResolvedValue([]);
    vi.spyOn(assessmentApi, 'frameworks').mockResolvedValue(frameworks);
    return vi.spyOn(assessmentApi, 'create').mockResolvedValue({ id: 11 } as Assessment);
}

async function openDialog() {
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter><AssessmentsPage /></MemoryRouter>
        </QueryClientProvider>,
    );
    fireEvent.click((await screen.findAllByRole('button', { name: 'New assessment' }, { timeout: 5000 }))[0]);
    await screen.findByText('ACN baseline');
    fireEvent.change(screen.getByLabelText('Title'), { target: { value: 'Baseline 2026' } });
}

beforeEach(async () => {
    await i18n.changeLanguage('en');
    localStorage.clear();
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'anna', role: 'admin', full_name: 'Anna', org_id: 2 } });
});

afterEach(() => { vi.restoreAllMocks(); });

describe('new assessment', () => {
    it('proposes the entity type of the NIS2 profile for the ACN baseline and sends the one chosen', async () => {
        const create = mockApi('essential');
        await openDialog();
        // Only the ACN baseline asks for it.
        expect(screen.queryByLabelText(/Entity type/)).toBeNull();
        fireEvent.click(screen.getByRole('checkbox', { name: /ACN baseline/ }));
        const select = await screen.findByLabelText<HTMLSelectElement>(/Entity type/);
        await waitFor(() => expect(select.value).toBe('essential'));
        expect(select.options[0].textContent).toContain('87');
        expect(select.options[1].textContent).toContain('116');
        fireEvent.change(select, { target: { value: 'important' } });
        fireEvent.click(screen.getByRole('button', { name: 'Create and start' }));
        await waitFor(() => expect(create).toHaveBeenCalled());
        expect(create.mock.calls[0]).toEqual([2, expect.objectContaining({ frameworks: ['quickcheck', 'acn_base'], entity_type: 'important' })]);
    });

    it('leaves the entity type out of the other catalogs, and says when the profile has none', async () => {
        const create = mockApi();
        await openDialog();
        const acn = screen.getByRole('checkbox', { name: /ACN baseline/ });
        fireEvent.click(acn);
        expect((await screen.findByLabelText<HTMLSelectElement>(/Entity type/)).value).toBe('important');
        expect(screen.getByText(/does not state the entity type/)).toBeTruthy();
        fireEvent.click(acn);
        fireEvent.click(screen.getByRole('button', { name: 'Create and start' }));
        await waitFor(() => expect(create).toHaveBeenCalled());
        expect(create.mock.calls[0][1]).not.toHaveProperty('entity_type');
    });
});
