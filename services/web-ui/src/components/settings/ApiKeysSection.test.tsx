import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { API_KEY_SCOPES, apiKeysApi, type ApiKey } from '@/api/apiKeys';
import i18n from '@/i18n';
import { ApiKeysSection } from './ApiKeysSection';

const key = (k: Partial<ApiKey>): ApiKey => ({
    id: 1, org_id: 7, name: 'x', key_prefix: 'oe_1a2b3c4d', scopes: ['occupancy'], created_at: '2026-01-10T03:00:00Z', created_by: 'anna',
    expires_at: null, expired: false, expires_soon: false, last_used_at: null, ...k,
});

const show = () => render(
    <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter><ApiKeysSection orgId={7} /></MemoryRouter>
    </QueryClientProvider>,
);

describe('ApiKeysSection', () => {
    beforeEach(async () => { await i18n.changeLanguage('en'); });

    it('makes a key for one thing, with an end, and shows it once', async () => {
        vi.spyOn(apiKeysApi, 'list').mockResolvedValue([]);
        const create = vi.spyOn(apiKeysApi, 'create').mockResolvedValue({ ...key({}), key: 'oe_1a2b3c4d_secret' });
        show();
        expect(await screen.findByText('No API keys')).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'New API key' }));
        const button = await screen.findByRole('button', { name: /^Create/ }) as HTMLButtonElement;
        fireEvent.change(screen.getByLabelText('Name'), { target: { value: ' Rooms ' } });
        expect(button.disabled).toBe(true); // a key for nothing
        fireEvent.click(screen.getByLabelText(/^Calendar/));
        expect(button.disabled).toBe(false);
        fireEvent.click(button);
        await waitFor(() => expect(create).toHaveBeenCalled());
        const [org, body] = create.mock.calls[0];
        expect([org, body.name, body.scopes]).toEqual([7, 'Rooms', ['occupancy']]);
        const days = (new Date(body.expires_at as string).getTime() - Date.now()) / 86_400_000;
        expect(Math.round(days)).toBe(365);

        const shown = await screen.findByDisplayValue('oe_1a2b3c4d_secret') as HTMLInputElement;
        expect(shown.type).toBe('password'); // hidden until asked
        fireEvent.keyDown(shown, { key: 'Escape' });
        expect(screen.getByDisplayValue('oe_1a2b3c4d_secret')).toBeTruthy();
    });

    it('says what each key is for and when it ends', async () => {
        vi.spyOn(apiKeysApi, 'list').mockResolvedValue([
            key({ id: 1, name: 'Rooms' }),
            key({ id: 2, name: 'Fire panel', scopes: ['special-systems'], expires_at: '2026-01-15T03:00:00Z', expired: true }),
            key({ id: 3, name: 'edge-1', scopes: ['edge'], edge_agent_name: 'Hall box' }),
        ]);
        show();
        expect(await screen.findByText('Rooms')).toBeTruthy();
        expect(screen.getByText(/^Expired on /)).toBeTruthy();
        expect(screen.getAllByText('None')).toHaveLength(2);
        expect(screen.getByText('Hall box')).toBeTruthy();
    });

    it('names every use in both languages', () => {
        for (const lng of ['it', 'en']) {
            for (const scope of API_KEY_SCOPES) {
                expect(i18n.exists(`settingsUx.api_keys.scope.${scope}`, { lng }), `${lng} ${scope}`).toBe(true);
                expect(i18n.exists(`settingsUx.api_keys.scope_help.${scope}`, { lng }), `${lng} ${scope}`).toBe(true);
            }
        }
    });
});
