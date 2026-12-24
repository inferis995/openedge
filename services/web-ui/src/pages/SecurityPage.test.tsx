import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { securityApi, type SecurityOverview } from '@/api/security';
import SecurityPage from './SecurityPage';

vi.mock('@/components/settings/OutboundPolicyCard', () => ({ OutboundPolicyCard: () => null }));
vi.mock('@/components/settings/SettingsPageHeader', () => ({ SettingsPageHeader: () => null }));

beforeEach(async () => { await i18n.changeLanguage('en'); });
afterEach(() => { vi.restoreAllMocks(); });

it('links an organizational measure to its register, and never counts it as passed', async () => {
    vi.spyOn(securityApi, 'overview').mockResolvedValue({ score: 80, score_breakdown: {}, checks: [] } as unknown as SecurityOverview);
    vi.spyOn(securityApi, 'events').mockResolvedValue([]);
    vi.spyOn(securityApi, 'compliance').mockResolvedValue([
        { id: 'incident_handling', name: 'Gestione incidenti', state: 'not_assessed', detail: 'Misura organizzativa: 1 incidente aperto nel registro', link: '/incidents' },
        { id: 'risk_management', name: 'Gestione del rischio', state: 'not_assessed', detail: 'Misura organizzativa: il modulo non è attivo' },
        { id: 'mfa', name: 'MFA', state: 'pass', detail: '2 admin' },
    ]);
    render(<MemoryRouter><SecurityPage /></MemoryRouter>);
    expect(await screen.findByText(/1 incidente aperto/)).toBeTruthy();
    const links = screen.getAllByRole('link', { name: /Open the page of/ });
    expect(links.map((a) => a.getAttribute('href'))).toEqual(['/incidents']);
    expect(screen.getByText('1/1 passed', { exact: false })).toBeTruthy();
});
