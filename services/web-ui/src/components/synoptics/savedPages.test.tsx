import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import { synopticsApi, type Synoptic, type SynopticWidget } from '@/api/synoptics';
import { tagsApi } from '@/api/tags';
import TvSynopticsPage from '@/pages/TvSynopticsPage';
import PinnedSynopticCard from './PinnedSynopticCard';
import { currentWidget, WIDGET_CATALOG } from './widgetCatalog';

vi.mock('@/hooks/useRealtime', () => ({ useRealtime: () => ({ values: new Map(), connected: true }) }));
vi.mock('@/hooks/usePinnedSynoptics', () => ({ usePinnedSynoptics: () => ({ pins: [11, 12, 13], toggle: vi.fn() }) }));

const widget = (w: Partial<SynopticWidget>): SynopticWidget => ({ id: 'w', type: 'label', x: 0, y: 0, w: 100, h: 60, ...w } as SynopticWidget);
const page = (id: number, layout: SynopticWidget[]) =>
    ({ id, name: `Page ${id}`, canvas_w: 800, canvas_h: 400, background_color: '#ffffff', layout } as Synoptic);
const show = (ui: React.ReactElement) =>
    render(<QueryClientProvider client={new QueryClient()}><MemoryRouter>{ui}</MemoryRouter></QueryClientProvider>);

afterEach(() => vi.restoreAllMocks());

describe('widgets of earlier releases', () => {
    it.each([['agl', 'lighting'], ['bhs', 'conveyor']])('%s is drawn by %s, with its settings', (was, is) => {
        const saved = widget({ type: was as SynopticWidget['type'], tagId: 4, label: 'A', config: { faultValues: [9] } });
        const now = currentWidget(saved);
        expect(now).toMatchObject({ type: is, tagId: 4, label: 'A', config: { faultValues: [9] } });
        expect(WIDGET_CATALOG.some((c) => c.type === now.type)).toBe(true);
    });

    it('a belt keeps the fault and warning values it had without saying so', () => {
        expect(currentWidget(widget({ type: 'bhs' as SynopticWidget['type'] })).config).toEqual({ faultValues: [3], warnValues: [2] });
    });

    it('leaves the others as they are', () => {
        const w = widget({ type: 'conveyor' });
        expect(currentWidget(w)).toBe(w);
    });
});

describe('pinned synoptics', () => {
    it('fills in the value a label is bound to', async () => {
        vi.spyOn(synopticsApi, 'get').mockResolvedValue(page(11, [widget({ label: 'Now {{value}}', config: { tagBinding: 7 } })]));
        vi.spyOn(tagsApi, 'getShadowBatch').mockResolvedValue([{ tag_id: 7, value: 42, quality: 0, ts: '2026-01-01T00:00:00Z' }] as never);
        show(<PinnedSynopticCard synopticId={11} />);
        expect(await screen.findByText(/Now 42/)).toBeInTheDocument();
    });

    it('on a wall screen any page is one tap away, and the way out is the dashboard', async () => {
        const get = vi.spyOn(synopticsApi, 'get').mockImplementation(async (id) => page(id, []));
        vi.spyOn(tagsApi, 'getShadowBatch').mockResolvedValue([]);
        show(<TvSynopticsPage />);
        const third = i18n.t('tvSynoptics.page', { n: 3 });
        screen.getByRole('button', { name: third }).click();
        await vi.waitFor(() => expect(get).toHaveBeenCalledWith(13));
        expect(screen.getByRole('button', { name: third })).toHaveAttribute('aria-current', 'true');
        expect(screen.getByRole('link', { name: i18n.t('common.close') })).toHaveAttribute('href', '/');
    });
});
