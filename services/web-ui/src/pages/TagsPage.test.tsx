import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { AxiosError, type AxiosResponse } from 'axios';
import { toast } from 'sonner';
import '@/i18n';
import i18n from '@/i18n';
import { tagsApi } from '@/api/tags';
import { gatewaysApi } from '@/api/gateways';
import { historyApi } from '@/api/history';
import { alarmsApi } from '@/api/alarms';
import { modulesApi } from '@/api/modules';
import * as confirm from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { NEW_TAG } from '@/components/tags/tagFields';
import type { Gateway, Tag } from '@/types';
import TagsPage from './TagsPage';

// No socket in a test: the live values are the ones read at load.
const realtime = vi.hoisted(() => vi.fn());
vi.mock('@/hooks/useRealtime', () => ({ useRealtime: realtime }));

const tag = (id: number, alias: string, gateway_id = 1, more: Partial<Tag> = {}): Tag => ({
    ...NEW_TAG, id, gateway_id, code: `4000${id}`, alias, sort_order: id, historize: true, rev: 1, created_at: '2026-01-01T00:00:00Z',
    forced_value: null, forced_until: null, forced_by: '', forced_reason: '', forced_at: null, ...more,
});
const TAGS = [tag(1, 'temperatura_cella_1'), tag(2, 'temperatura_cella_2'), tag(3, 'pressione_aria'), tag(4, 'potenza_attiva', 2)];
const GATEWAYS = [
    { id: 1, area_id: 1, name: 'Gateway celle', driver_type: 'MODBUS_TCP', connection_config: {}, scan_rate_ms: 1000, enabled: true },
    { id: 2, area_id: 1, name: 'Centrale', driver_type: 'S7', connection_config: {}, scan_rate_ms: 1000, enabled: true },
] as Gateway[];

/** The server's side: it filters and pages. */
const serve = (all: Tag[]) => vi.spyOn(tagsApi, 'getPage').mockImplementation(async (q, limit, offset) => {
    const found = all.filter((t) => (!q.q || t.alias.includes(q.q)) && (!q.gateway_id || t.gateway_id === q.gateway_id) && (!q.forced || t.forced_value !== null));
    return { tags: found.slice(offset, offset + limit), total: found.length };
});

function renderAt(path: string) {
    const router = createMemoryRouter([{ path: '/tags', element: <TagsPage /> }], { initialEntries: [path] });
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <RouterProvider router={router} />
        </QueryClientProvider>,
    );
    return router;
}

// The desktop table's tag names (the phone cards repeat them, hidden by CSS only).
const tableNames = () => {
    const table = screen.getByRole('table');
    return within(table).queryAllByRole('row').slice(1)
        .map((r) => r.querySelector('td:nth-child(2) .font-medium')?.textContent ?? '');
};

const rowOf = (name: string) => within(within(screen.getByRole('table')).getByText(name).closest('tr') as HTMLElement);
const choose = (name: string) => fireEvent.click(rowOf(name).getByRole('checkbox'));
const openMenu = (name: string) => fireEvent.keyDown(rowOf(name).getByRole('button', { name: `Azioni per ${name}` }), { key: 'Enter' });
const pick = async (name: string, action: string) => {
    openMenu(name);
    fireEvent.click(await screen.findByRole('menuitem', { name: action }));
};

beforeEach(async () => {
    await i18n.changeLanguage('it');
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'u', role: 'admin', full_name: 'U', org_id: 1 } });
    useNavigationStore.setState({ selectedOrgId: 1, selectedSiteId: null, selectedAreaId: null });
    realtime.mockReturnValue({ values: new Map(), connected: true });
    serve(TAGS);
    vi.spyOn(tagsApi, 'getShadows').mockResolvedValue([]);
    vi.spyOn(gatewaysApi, 'getAll').mockResolvedValue(GATEWAYS);
    vi.spyOn(alarmsApi, 'getActiveAlarms').mockResolvedValue([]);
    vi.spyOn(alarmsApi, 'getAllAlarmCounts').mockResolvedValue({});
    vi.spyOn(modulesApi, 'forOrg').mockRejectedValue(new Error('offline'));
    vi.spyOn(historyApi.storage, 'list').mockRejectedValue(new Error('offline'));
});
afterEach(() => {
    vi.restoreAllMocks();
    useAuthStore.setState({ token: null, user: null });
    localStorage.clear();
});

describe('tags page', () => {
    it('refilters when the command palette opens /tags?q= again while on the page', async () => {
        const router = renderAt('/tags?q=cella_1');
        await waitFor(() => expect(tableNames()).toEqual(['temperatura_cella_1']));
        await act(() => router.navigate('/tags?q=pressione'));
        await waitFor(() => expect(tableNames()).toEqual(['pressione_aria']));
        // The same search again (a new location, the same URL) after typing something else.
        fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'potenza' } });
        await waitFor(() => expect(tableNames()).toEqual(['potenza_attiva']));
        await act(() => router.navigate('/tags?q=pressione'));
        await waitFor(() => expect(tableNames()).toEqual(['pressione_aria']));
    });

    it('filters by gateway through the shared toolbar', async () => {
        vi.spyOn(alarmsApi, 'getGatewayAlarmCounts').mockResolvedValue({});
        renderAt('/tags?gateway_id=2');
        await waitFor(() => expect(tableNames()).toEqual(['potenza_attiva']));
    });

    it('deletes the chosen rows, asks again for those in use, and keeps chosen what is still there', async () => {
        const remove = vi.spyOn(tagsApi, 'deleteMany')
            .mockResolvedValueOnce({ deleted: [1], in_use: [{ id: 2, alias: 'temperatura_cella_2', uses: [{ kind: 'synoptic', id: 4, name: 'Celle' }] }], held: [{ id: 3, alias: 'pressione_aria', hold: 'Fermo 2026' }] })
            .mockResolvedValueOnce({ deleted: [2], in_use: [], held: [] });
        const ask = vi.spyOn(confirm, 'confirmAction').mockResolvedValue(true);
        const said = vi.spyOn(toast, 'error');
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(4));
        // The fourth is already gone, deleted by somebody else: the server names it nowhere.
        for (const name of ['temperatura_cella_1', 'temperatura_cella_2', 'pressione_aria', 'potenza_attiva']) choose(name);
        const bulk = screen.getByRole('region', { name: 'Azioni sui tag selezionati' });
        fireEvent.click(within(bulk).getByRole('button', { name: 'Elimina' }));
        expect(await within(bulk).findByText('1 selezionato')).toBeTruthy();
        expect(remove.mock.calls).toEqual([[[1, 2, 3, 4], false], [[2], true]]);
        expect(ask.mock.calls[1][0].title).toBe('Eliminare anche 1 tag in uso?');
        expect(rowOf('pressione_aria').getByRole('checkbox', { checked: true })).toBeTruthy();
        expect(said).toHaveBeenCalledWith('1 tag non è stato eliminato', expect.objectContaining({
            description: 'Il blocco legale «Fermo 2026» conserva lo storico di pressione_aria: va rilasciato prima di eliminare.',
        }));
    });

    it('keeps the selection when the deletion is given up', async () => {
        const remove = vi.spyOn(tagsApi, 'deleteMany');
        vi.spyOn(confirm, 'confirmAction').mockResolvedValue(false);
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(4));
        choose('pressione_aria');
        fireEvent.click(within(screen.getByRole('region', { name: 'Azioni sui tag selezionati' })).getByRole('button', { name: 'Elimina' }));
        await act(async () => {});
        expect(remove).not.toHaveBeenCalled();
        expect(screen.getByText('1 selezionato')).toBeTruthy();
    });

    it('says in words which legal hold keeps a tag', async () => {
        vi.spyOn(tagsApi, 'usage').mockResolvedValue([]);
        vi.spyOn(tagsApi, 'delete').mockRejectedValue(new AxiosError('refused', undefined, undefined, {}, {
            status: 409, data: { code: 'legal_hold', error: 'the history of "pressione_aria" is under a legal hold', hold: 'Causa "Rossi"' },
        } as AxiosResponse));
        vi.spyOn(confirm, 'confirmAction').mockResolvedValue(true);
        const said = vi.spyOn(toast, 'error');
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(4));
        await pick('pressione_aria', 'Elimina');
        await waitFor(() => expect(said).toHaveBeenCalledWith('Impossibile eliminare il tag', expect.objectContaining({
            description: 'Il blocco legale «Causa "Rossi"» conserva lo storico di pressione_aria: va rilasciato prima di eliminare.',
        })));
    });

    it('leaves out of the selection a tag deleted from its row, and gives the bulk change the tags as they are now', async () => {
        const all = [...TAGS];
        serve(all);
        vi.spyOn(tagsApi, 'usage').mockResolvedValue([]);
        vi.spyOn(tagsApi, 'delete').mockImplementation(async (id) => { all.splice(all.findIndex((t) => t.id === id), 1); });
        vi.spyOn(tagsApi, 'update').mockImplementation(async (id, set) => {
            const i = all.findIndex((t) => t.id === id);
            return (all[i] = { ...all[i], ...set } as Tag);
        });
        vi.spyOn(confirm, 'confirmAction').mockResolvedValue(true);
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(4));
        choose('temperatura_cella_1');
        choose('pressione_aria');
        await pick('pressione_aria', 'Elimina');
        expect(await screen.findByText('1 selezionato')).toBeTruthy();
        await waitFor(() => expect(tableNames()).toHaveLength(3));
        await pick('temperatura_cella_1', i18n.t('tagsPage.disable'));
        openMenu('temperatura_cella_1');
        await screen.findByRole('menuitem', { name: i18n.t('tagsPage.enable') });
        fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
        fireEvent.click(screen.getByRole('button', { name: 'Modifica' }));
        const dialog = within(await screen.findByRole('dialog', { name: 'Modifica 1 tag' }));
        fireEvent.keyDown(dialog.getByRole('button', { name: i18n.t('tagBulk.add_field') }), { key: 'Enter' });
        fireEvent.click(await screen.findByRole('menuitem', { name: i18n.t('tags.fields.enabled') }));
        expect(await dialog.findByText('Adesso: No')).toBeTruthy();
    });

    it('moves a tag by one place in the whole order of its gateway, also from one page to the other', async () => {
        const all = Array.from({ length: 60 }, (_, i) => tag(i + 1, `t${i + 1}`, 1, { sort_order: 0 }));
        serve(all);
        vi.spyOn(tagsApi, 'getAll').mockResolvedValue(all);
        vi.spyOn(alarmsApi, 'getGatewayAlarmCounts').mockResolvedValue({});
        const reorder = vi.spyOn(tagsApi, 'reorder').mockResolvedValue();
        renderAt('/tags?gateway_id=1');
        await waitFor(() => expect(tableNames()).toHaveLength(50));
        openMenu('t1');
        expect((await screen.findByRole('menuitem', { name: 'Sposta su' })).getAttribute('aria-disabled')).toBe('true');
        fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
        await pick('t50', 'Sposta giù');
        await waitFor(() => expect(reorder.mock.lastCall![0].slice(48, 52)).toEqual([49, 51, 50, 52]));
        fireEvent.click(screen.getByRole('button', { name: 'Pagina successiva' }));
        await waitFor(() => expect(tableNames()[0]).toBe('t51'));
        await pick('t51', 'Sposta su');
        await waitFor(() => expect(reorder).toHaveBeenCalledTimes(2));
        expect(reorder.mock.lastCall![0].slice(48, 52)).toEqual([49, 51, 50, 52]);
        openMenu('t60');
        expect((await screen.findByRole('menuitem', { name: 'Sposta giù' })).getAttribute('aria-disabled')).toBe('true');
        // Two full pages of rows: slow on a machine that has other work.
    }, 20_000);

    it('says why a value cannot be written', async () => {
        useAuthStore.setState({ token: 't', user: { id: 2, username: 'o', role: 'user', full_name: 'O', org_id: 1, permissions: { can_write_tags: true } } });
        serve([tag(1, 'lettura', 1, { write_access: 'none' }), tag(2, 'riservato', 1, { write_access: 'admin' }), tag(3, 'libero')]);
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(3));
        for (const [name, label] of [['lettura', 'Scrivi valore (sola lettura)'], ['riservato', 'Scrivi valore (solo amministratori)'], ['libero', 'Scrivi valore']]) {
            openMenu(name);
            expect((await screen.findByRole('menuitem', { name: label })).getAttribute('aria-disabled')).toBe(name === 'libero' ? null : 'true');
            fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
        }
    });

    it('does not take the value of a forced tag for good when its gateway is gone', async () => {
        serve([tag(1, 'cella', 1, { forced_value: '4', forced_by: 'anna' })]);
        vi.spyOn(tagsApi, 'getShadows').mockResolvedValue([{ tag_id: 1, value: 4, quality: 2, reason: 'comm_failure', ts: Date.now() - 5 * 60_000, source: 'live' }]);
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(1));
        expect(await rowOf('cella').findByText('Non risponde')).toBeTruthy();
        expect(rowOf('cella').getByText(/^Forzato a 4,00/)).toBeTruthy();
        // A bad value has the time it turned bad.
        expect(rowOf('cella').getByText('da 5 min').title).toMatch(/^Ultimo aggiornamento: /);
    });

    it('shows a skeleton, not an unknown value, for the rows whose value has not come yet', async () => {
        serve(Array.from({ length: 60 }, (_, i) => tag(i + 1, `t${i + 1}`)));
        const shadow = (id: number) => ({ tag_id: id, value: 1, quality: 0, ts: Date.now(), source: 'live' as const });
        vi.spyOn(tagsApi, 'getShadows').mockImplementation(async (ids) => (ids.includes(51) ? new Promise(() => {}) : ids.map(shadow)));
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(50));
        expect(await rowOf('t1').findByText('Valido')).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Pagina successiva' }));
        await waitFor(() => expect(tableNames()[0]).toBe('t51'));
        expect(screen.queryByText('Sconosciuto')).toBeNull();
    });

    it('reads the tags in alarm again while they are on show', async () => {
        vi.useFakeTimers({ shouldAdvanceTime: true });
        try {
            const page = serve(TAGS);
            renderAt('/tags');
            await waitFor(() => expect(tableNames()).toHaveLength(4));
            fireEvent.click(screen.getByRole('radio', { name: 'In allarme' }));
            await waitFor(() => expect(page.mock.lastCall![0]).toMatchObject({ in_alarm: true }));
            const before = page.mock.calls.length;
            await act(() => vi.advanceTimersByTimeAsync(16_000));
            expect(page.mock.calls.length).toBe(before + 1);
        } finally {
            vi.useRealTimers();
        }
    });

    it('keeps the list on show when reading it again fails', async () => {
        vi.useFakeTimers({ shouldAdvanceTime: true });
        try {
            const page = serve(TAGS);
            renderAt('/tags');
            await waitFor(() => expect(tableNames()).toHaveLength(4));
            page.mockRejectedValue(new Error('no network'));
            const before = page.mock.calls.length;
            await act(() => vi.advanceTimersByTimeAsync(61_000));
            expect(page.mock.calls.length).toBeGreaterThan(before);
            expect(tableNames()).toHaveLength(4);
        } finally {
            vi.useRealTimers();
        }
    });

    it('names each row\'s actions and keeps the history in sight', async () => {
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(4));
        const row = within(screen.getByRole('table')).getByText('pressione_aria').closest('tr') as HTMLElement;
        expect(within(row).getByRole('button', { name: /storico/i })).toBeTruthy();
        expect(within(row).getByRole('button', { name: 'Azioni per pressione_aria' })).toBeTruthy();
    });

    it('says what is wrong with a value, and that a tag was never read', async () => {
        vi.spyOn(tagsApi, 'getShadows').mockResolvedValue([
            { tag_id: 1, value: 4.2, quality: 0, ts: Date.now(), source: 'live' },
            { tag_id: 2, value: 4.2, quality: 2, reason: 'comm_failure', ts: Date.now(), source: 'live' },
            { tag_id: 3, value: null, quality: 2, reason: 'no_data', ts: 0, source: 'unknown' },
        ]);
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(4));
        await waitFor(() => expect(rowOf('temperatura_cella_1').getByText('Valido')).toBeTruthy());
        expect(rowOf('temperatura_cella_2').getByText('Non risponde').closest('[title]')?.getAttribute('title')).toMatch(/controlla/);
        expect(rowOf('pressione_aria').getByText('Mai ricevuto')).toBeTruthy();
    });

    it('asks for a page of the list, and for the values of its rows only', async () => {
        const page = serve(Array.from({ length: 120 }, (_, i) => tag(i + 1, `t${i + 1}`)));
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(50));
        const ids = () => [...realtime.mock.lastCall![1] as Set<number>];
        expect(ids()).toEqual(Array.from({ length: 50 }, (_, i) => i + 1));
        fireEvent.click(screen.getByRole('button', { name: 'Pagina successiva' }));
        await waitFor(() => expect(ids()[0]).toBe(51));
        expect(page.mock.lastCall!.slice(1)).toEqual([50, 50]);
        // A filter starts again from the first page.
        fireEvent.click(screen.getByRole('radio', { name: 'Forzati' }));
        await waitFor(() => expect(page.mock.lastCall).toEqual([expect.objectContaining({ forced: true }), 50, 0]));
    });

    it('chooses every tag the filters leave, for a change of all', async () => {
        const page = serve(Array.from({ length: 120 }, (_, i) => tag(i + 1, `t${i + 1}`)));
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(50));
        fireEvent.click(screen.getByRole('checkbox', { name: 'Seleziona tutti' }));
        fireEvent.click(screen.getByRole('button', { name: 'Seleziona tutti i 120 tag che corrispondono ai filtri' }));
        expect(await screen.findByText('120 selezionati')).toBeTruthy();
        expect(page.mock.lastCall!.slice(1)).toEqual([1000, 0]);
        fireEvent.click(screen.getByRole('button', { name: 'Modifica' }));
        expect(await screen.findByRole('dialog', { name: 'Modifica 120 tag' })).toBeTruthy();
    });

    it('says in the row who forced a value and until when', async () => {
        serve([tag(1, 'cella', 1, { forced_value: '4', forced_by: 'anna', forced_reason: 'Taratura', forced_until: null }),
            tag(2, 'scaduta', 1, { forced_value: '4', forced_by: 'anna', forced_until: '2020-01-01T00:00:00Z' })]);
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(2));
        expect(rowOf('cella').getByText('Forzato a 4,00 da anna finché qualcuno non lo toglie')).toBeTruthy();
        expect(rowOf('cella').getByText('Taratura')).toBeTruthy();
        expect(rowOf('scaduta').queryByText(/Forzato/)).toBeNull();
    });

    it('deletes a tag after saying what uses it', async () => {
        const remove = vi.spyOn(tagsApi, 'delete').mockResolvedValue();
        vi.spyOn(tagsApi, 'usage').mockResolvedValue([{ kind: 'recipe', id: 1, name: 'Pane' }]);
        const ask = vi.spyOn(confirm, 'confirmAction').mockResolvedValue(true);
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(4));
        await pick('pressione_aria', 'Elimina');
        await waitFor(() => expect(remove).toHaveBeenCalledWith(3, true));
        expect(ask.mock.calls[0][0].description).toContain('Ricette: Pane');
    });
});
