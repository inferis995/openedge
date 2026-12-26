import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import i18n from '@/i18n';
import { synopticsApi, type Synoptic } from '@/api/synoptics';
import { tagsApi } from '@/api/tags';
import PinnedSynopticCard from './PinnedSynopticCard';

const socket = vi.hoisted(() => ({ values: new Map<number, unknown>(), connected: true }));
vi.mock('@/hooks/useRealtime', () => ({ useRealtime: () => ({ ...socket }) }));

const PAGE = {
    id: 1, name: 'Boilers', canvas_w: 800, canvas_h: 400, background_color: '#ffffff',
    layout: [{ id: 'a', type: 'tank', x: 0, y: 0, w: 100, h: 100, tagId: 7, label: 'Level' }],
} as unknown as Synoptic;
const client = new QueryClient();
client.setQueryData(['synoptic', 1], PAGE);
const card = () => <QueryClientProvider client={client}><PinnedSynopticCard synopticId={1} /></QueryClientProvider>;
const wait = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });

beforeAll(async () => { await i18n.changeLanguage('en'); });
beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(synopticsApi, 'get').mockResolvedValue(PAGE);
    vi.spyOn(tagsApi, 'getShadows').mockResolvedValue([]);
    Object.assign(socket, { values: new Map([[7, { value: 40, quality: 0, timestamp: 1 }]]), connected: true });
});
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); });

describe('a pinned synoptic', () => {
    it('does not show frozen values as good when the socket stays down', async () => {
        const { rerender } = render(card());
        await wait(10_000);
        expect(screen.queryByText('?')).toBeNull();

        socket.connected = false;
        rerender(card());
        await wait(4_000); // a moment: a wall screen has one at every page it opens
        expect(screen.queryByText('?')).toBeNull();
        await wait(2_000);
        expect(screen.getByText('?')).toBeTruthy();
        expect(screen.getByText('Not connected')).toBeTruthy(); // for the widgets that have no mark of their own

        socket.connected = true;
        rerender(card());
        await wait(0);
        expect(screen.queryByText('?')).toBeNull();
        expect(screen.queryByText('Not connected')).toBeNull();
    });

    it('marks a value forced by hand, live or as last known', async () => {
        socket.values = new Map();
        vi.mocked(tagsApi.getShadows).mockResolvedValue([{ tag_id: 7, value: 2, quality: 0, reason: 'manual', ts: 1, source: 'live' }]);
        render(card());
        await wait(0);
        expect(screen.getByRole('img', { name: 'Forced by hand' })).toBeTruthy();
    });
});
