import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { organizationsApi } from '@/api/organizations';
import { sitesApi } from '@/api/sites';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { Organization, Site } from '@/types';

import { commonZone, useKnownPlantZone } from './usePlantZone';

const zoneOf = (orgZone: string | undefined, sites: (string | undefined)[] | Error) => {
    vi.spyOn(organizationsApi, 'getAll').mockResolvedValue([{ id: 7, name: 'A', timezone: orgZone } as Organization]);
    const asked = vi.spyOn(sitesApi, 'getByOrg');
    if (sites instanceof Error) asked.mockRejectedValue(sites);
    else asked.mockResolvedValue(sites.map((timezone, id) => ({ id, timezone }) as Site));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
    return { asked, ...renderHook(() => useKnownPlantZone(), { wrapper }) };
};

describe('the plant\'s zone', () => {
    beforeEach(() => useNavigationStore.setState({ selectedOrgId: 7 }));
    afterEach(() => vi.restoreAllMocks());

    it('is the organization\'s, without asking for its sites', async () => {
        const { result, asked } = zoneOf('Europe/Rome', ['America/New_York']);
        expect(result.current).toBeUndefined();
        await waitFor(() => expect(result.current).toBe('Europe/Rome'));
        expect(asked).not.toHaveBeenCalled();
    });

    it('is its sites\' when the organization has none', async () => {
        const { result } = zoneOf('', [undefined, 'America/New_York']);
        await waitFor(() => expect(result.current).toBe('America/New_York'));
    });

    it('is UTC when nothing says it', async () => {
        const { result } = zoneOf(undefined, new Error('refused'));
        await waitFor(() => expect(result.current).toBe('UTC'));
    });

    it('is nobody\'s when the sites are in two', () => {
        expect(commonZone([{ timezone: 'Europe/Rome' }, { timezone: 'America/New_York' }])).toBeUndefined();
        expect(commonZone(undefined)).toBeUndefined();
    });
});
