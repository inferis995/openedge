import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { toast } from 'sonner';
import i18n from '@/i18n';
import { alarmsApi } from '@/api/alarms';
import { synopticsApi, type Synoptic, type SynopticWidget } from '@/api/synoptics';
import { tagsApi } from '@/api/tags';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { TagWithHierarchy } from '@/types/trend';
import SynopticEditorPage from './SynopticEditorPage';

vi.mock('@/hooks/useRealtime', () => { const live = { values: new Map(), connected: true }; return { useRealtime: () => live }; });
vi.mock('@/hooks/usePinnedSynoptics', () => ({ usePinnedSynoptics: () => ({ isPinned: () => false, toggle: vi.fn() }) }));
vi.mock('@/lib/confirm', () => ({ confirmAction: vi.fn().mockResolvedValue(true) }));

const widget = (w: Partial<SynopticWidget>): SynopticWidget => ({ id: 'w', type: 'value', x: 0, y: 0, w: 100, h: 60, ...w } as SynopticWidget);
const page = (id: number, layout: SynopticWidget[]) =>
    ({ id, name: `Page ${id}`, canvas_w: 800, canvas_h: 400, background_color: '#ffffff', layout, updated_at: '' } as unknown as Synoptic);
const open = (id: number) => render(
    <MemoryRouter initialEntries={[`/synoptics/${id}`]}>
        <Routes><Route path="/synoptics/:id" element={<SynopticEditorPage mode="view" />} /></Routes>
    </MemoryRouter>,
);

beforeEach(async () => {
    await i18n.changeLanguage('en');
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'u', role: 'user', full_name: 'U', org_id: 1 } });
    useNavigationStore.setState({ selectedOrgId: 1 });
    vi.spyOn(synopticsApi, 'list').mockResolvedValue({ items: [] } as never);
    vi.spyOn(alarmsApi, 'getActiveAlarms').mockResolvedValue([]);
    vi.spyOn(tagsApi, 'getAllWithHierarchy').mockResolvedValue([]);
});
afterEach(() => { vi.restoreAllMocks(); useAuthStore.setState({ token: null, user: null }); });

describe('a synoptic', () => {
    it('asks for the last values of the page it jumps to, with as many tags as the one before', async () => {
        vi.spyOn(synopticsApi, 'get').mockImplementation(async (id) => page(id, [
            widget({ tagId: id * 10 }),
            widget({ id: 'go', type: 'button', label: 'Next', config: { navigateSynopticId: 2 } }),
        ]));
        const shadows = vi.spyOn(tagsApi, 'getShadows').mockImplementation(async (ids) =>
            ids.map((id) => ({ tag_id: id, value: id + 0.5, quality: 0, reason: id === 20 ? 'manual' : undefined, ts: 1, source: 'historic' })));
        open(1);
        expect(await screen.findByText('10.5')).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Next' }));
        expect(await screen.findByText('20.5')).toBeTruthy();
        expect(shadows).toHaveBeenLastCalledWith([20]);
        expect(screen.getByRole('img', { name: 'Forced by hand' })).toBeTruthy();
    });

    it('says that a release was not confirmed', async () => {
        vi.spyOn(synopticsApi, 'get').mockResolvedValue(page(1, [widget({ type: 'setpoint', tagId: 5 })]));
        vi.spyOn(tagsApi, 'getShadows').mockResolvedValue([]);
        vi.mocked(tagsApi.getAllWithHierarchy).mockResolvedValue([{ id: 5, alias: 'Setpoint', driver_type: 'BACNET_IP' } as unknown as TagWithHierarchy]);
        vi.spyOn(tagsApi, 'releaseTag').mockResolvedValue({ confirmed: false } as Awaited<ReturnType<typeof tagsApi.releaseTag>>);
        const warning = vi.spyOn(toast, 'warning');
        open(1);
        fireEvent.click(await screen.findByRole('button', { name: 'Release command' }));
        await waitFor(() => expect(warning).toHaveBeenCalledWith('Sent, not confirmed', expect.anything()));
    });
});
