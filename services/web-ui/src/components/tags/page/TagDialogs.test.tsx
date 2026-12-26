import type { ReactElement } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { AxiosError, type AxiosResponse } from 'axios';
import i18n from '@/i18n';
import { alarmWorkflowApi } from '@/api/alarmWorkflow';
import { rulesApi } from '@/api/calc';
import { gatewaysApi } from '@/api/gateways';
import { tagsApi } from '@/api/tags';
import * as confirm from '@/lib/confirm';
import type { Gateway, Tag } from '@/types';
import { TagAlarmsTab } from '../TagAlarmsTab';
import { NEW_TAG } from '../tagFields';
import { TagBulkDialog } from './TagBulkDialog';
import { TagForceDialog } from './TagForceDialog';
import { TagFormDialog } from './TagFormDialog';
import { TagUsage } from './TagUsage';
import { TagWriteDialog } from './TagWriteDialog';

const show = (ui: ReactElement) => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter>{ui}</MemoryRouter></QueryClientProvider>,
);
const refusal = (status: number, data: object) => new AxiosError('refused', undefined, undefined, {}, { status, data } as AxiosResponse);

const SAVED: Tag = {
    ...NEW_TAG, id: 7, gateway_id: 2, code: 'DB1.DBD0', alias: 'Pressione aria', data_type: 'REAL', eu_unit: 'bar', historize: true,
    forced_value: null, forced_until: null, forced_by: '', forced_reason: '', forced_at: null, rev: 4, created_at: '2026-01-01T00:00:00Z',
};
const GATEWAY = { id: 2, area_id: 1, name: 'Linea 1', driver_type: 'S7', connection_config: {}, scan_rate_ms: 1000, enabled: true } as Gateway;

function form(editing: Tag | null, driver_type = 'S7') {
    const onClose = vi.fn();
    show(<TagFormDialog editing={editing} gateway={{ ...GATEWAY, driver_type } as Gateway} forecastAvailable={false} onClose={onClose} onChanged={() => {}}
        live={{ value: 6.2, quality: 0, timestamp: Date.now() }} />);
    return onClose;
}
const field = (id: string) => document.getElementById(id) as HTMLInputElement;
const type = (id: string, value: string) => fireEvent.change(field(id), { target: { value } });
const open = (section: string) => fireEvent.click(screen.getByRole('button', { name: new RegExp(`^${section}`) }));
const click = (name: string | RegExp) => fireEvent.click(screen.getByRole('button', { name }));

beforeEach(() => i18n.changeLanguage('it'));
afterEach(() => vi.restoreAllMocks());

describe('tag form', () => {
    it('sends name, address and type of a simple tag, and nothing else', async () => {
        const create = vi.spyOn(tagsApi, 'create').mockResolvedValue({ ...SAVED });
        const onClose = form(null);
        type('tag-alias', ' Livello vasca ');
        type('tag-code', 'DB1.DBD8');
        type('tag-eu_unit', 'm');
        click('Crea tag');
        await waitFor(() => expect(onClose).toHaveBeenCalled());
        expect(create).toHaveBeenCalledWith({ gateway_id: 2, alias: 'Livello vasca', code: 'DB1.DBD8', data_type: 'REAL', eu_unit: 'm', historize: true });
    });

    it('sends only what changed, with the version it started from', async () => {
        const update = vi.spyOn(tagsApi, 'update').mockResolvedValue({ ...SAVED });
        form(SAVED);
        open('Storico');
        fireEvent.change(screen.getByLabelText('Variazione minima'), { target: { value: '0,5' } });
        click(/^salva/i);
        await waitFor(() => expect(update).toHaveBeenCalledWith(7, { historize_deadband: 0.5, rev: 4 }));
    });

    it('sends nothing when nothing changed', async () => {
        const update = vi.spyOn(tagsApi, 'update');
        const onClose = form(SAVED);
        click(/^salva/i);
        await waitFor(() => expect(onClose).toHaveBeenCalled());
        expect(update).not.toHaveBeenCalled();
    });

    it('says what is missing next to its field, and opens the section it is in', () => {
        const create = vi.spyOn(tagsApi, 'create');
        form(null);
        open('Lettura');
        type('tag-scan_rate_ms', '10');
        open('Lettura');
        expect(field('tag-scan_rate_ms')).toBeNull();
        click('Crea tag');
        expect(create).not.toHaveBeenCalled();
        for (const id of ['tag-alias', 'tag-code', 'tag-scan_rate_ms']) expect(field(id).getAttribute('aria-invalid')).toBe('true');
        expect(document.activeElement).toBe(field('tag-alias'));
    });

    it('is not held back by what it no longer shows', async () => {
        const update = vi.spyOn(tagsApi, 'update').mockResolvedValue({ ...SAVED });
        form(SAVED);
        open('Storico');
        fireEvent.change(screen.getByLabelText('Variazione minima'), { target: { value: 'x' } });
        fireEvent.click(screen.getByLabelText(/^Ogni lettura/));
        open('Conversione');
        type('tag-conversion', 'linear');
        type('tag-scaling_raw_min', '');
        type('tag-conversion', 'none');
        open('Scrittura');
        type('tag-write_min', '9');
        type('tag-write_max', '1');
        type('tag-write_access', 'none');
        click(/^salva/i);
        await waitFor(() => expect(update).toHaveBeenCalledWith(7, { historize_mode: 'all', write_access: 'none', rev: 4 }));
    });

    it('forgets a wrong write limit when the address becomes one that is only read', async () => {
        const update = vi.spyOn(tagsApi, 'update').mockResolvedValue({ ...SAVED });
        form({ ...SAVED, code: '40001' }, 'MODBUS_TCP');
        open('Scrittura');
        type('tag-write_min', 'x');
        type('tag-code', '30001');
        click(/^salva/i);
        await waitFor(() => expect(update).toHaveBeenCalledWith(7, { code: '30001', rev: 4 }));
    });

    it('goes to the wrong cell of a table and says that something is to be put right', () => {
        const update = vi.spyOn(tagsApi, 'update');
        form(SAVED);
        open('Conversione');
        type('tag-conversion', 'table');
        click('Aggiungi punto');
        click(/^salva/i);
        expect(update).not.toHaveBeenCalled();
        expect(document.activeElement).toBe(screen.getByLabelText('Valore letto del punto 3'));
        expect(screen.getByText('Il punto 3 non è completo.')).toBeTruthy();
        expect(screen.getByText(/^Mancano dei dati/)).toBeTruthy();
    });

    it('does not lose the first of two names given to the same value', () => {
        const update = vi.spyOn(tagsApi, 'update');
        form(SAVED);
        open('Come si mostra');
        for (const [n, value, name] of [[1, '1', 'Marcia'], [2, '1,0', 'Guasto']]) {
            click('Aggiungi stato');
            fireEvent.change(screen.getByLabelText(`Valore dello stato ${n}`), { target: { value } });
            fireEvent.change(screen.getByLabelText(`Nome dello stato ${n}`), { target: { value: name } });
        }
        click(/^salva/i);
        expect(update).not.toHaveBeenCalled();
        expect(screen.getByText('Il valore 1 è scritto due volte.')).toBeTruthy();
        expect(document.activeElement).toBe(screen.getByLabelText('Valore dello stato 2'));
    });

    it('names an end of the scale by its place on the form', () => {
        form(SAVED);
        open('Conversione');
        type('tag-conversion', 'linear');
        fireEvent.change(screen.getByLabelText('Fine, valore del tag'), { target: { value: '0' } });
        click(/^salva/i);
        expect(screen.getByText('Fine, valore del tag: Inizio e fine devono essere diversi.')).toBeTruthy();
    });

    it('shows what the scale makes of the signal', () => {
        form(null);
        open('Conversione');
        type('tag-conversion', 'linear');
        type('tag-scaling_raw_min', '4');
        type('tag-scaling_raw_max', '20');
        type('tag-scaling_eu_max', '16');
        expect(screen.getByText('A metà').parentElement!.textContent).toBe('A metà128,00');
        type('tag-try', '8');
        expect(document.querySelector('output')!.textContent).toBe('4,00');
    });

    it('fills in address, type and JSON path from an example', () => {
        form(null, 'MQTT');
        click('Esempi');
        fireEvent.click(screen.getAllByText('data.temp', { exact: false })[0]);
        expect(field('tag-code').value).toBe('line1/oven');
        expect(field('tag-json_path').value).toBe('data.temp');
    });

    it('says that an address can only be read', () => {
        form(null);
        type('tag-code', 'IW64');
        expect(screen.getByText(/si legge soltanto/)).toBeTruthy();
        expect(screen.getByRole('button', { name: /^Scrittura/ }).textContent).toContain('Sola lettura');
    });

    it('puts what the server refuses next to the address', async () => {
        vi.spyOn(tagsApi, 'create').mockRejectedValue(refusal(400, { error: 'address: DB1.XYZ is not an S7 address', code: 'invalid', field: 'code' }));
        form(null);
        type('tag-alias', 'x');
        type('tag-code', 'DB1.XYZ');
        click('Crea tag');
        expect((await screen.findByText('Il server non lo accetta: DB1.XYZ is not an S7 address')).getAttribute('role')).toBe('alert');
        expect(field('tag-code').getAttribute('aria-invalid')).toBe('true');
    });

    it('gives the limits of the server in the words and the unit of the field', async () => {
        const update = vi.spyOn(tagsApi, 'update').mockRejectedValue(refusal(400, { error: 'historize_min_interval_ms must be…', code: 'out_of_range', field: 'historize_min_interval_ms', min: 0, max: 60000 }));
        form(SAVED);
        type('tag-alias', 'Pressione rete');
        open('Storico');
        click(/^salva/i);
        expect(await screen.findByText(/Da 0 a 60\.$/)).toBeTruthy();
        update.mockRejectedValue(refusal(400, { error: 'a REAL cannot be so', code: 'invalid' }));
        click(/^salva/i);
        expect(await screen.findByText('Il server non lo accetta: a REAL cannot be so')).toBeTruthy();
    });

    it('keeps the changes over a tag somebody else changed meanwhile', async () => {
        const update = vi.spyOn(tagsApi, 'update').mockRejectedValueOnce(refusal(409, { code: 'tag_changed', error: 'changed' })).mockResolvedValue({ ...SAVED });
        vi.spyOn(tagsApi, 'get').mockResolvedValue({ ...SAVED, alias: 'Pressione rete', rev: 5 });
        form(SAVED);
        type('tag-code', 'DB1.DBD4');
        click(/^salva/i);
        fireEvent.click(await screen.findByRole('button', { name: 'Ricarica il tag' }));
        await waitFor(() => expect(field('tag-alias').value).toBe('Pressione rete'));
        expect(field('tag-code').value).toBe('DB1.DBD4');
        click(/^salva/i);
        await waitFor(() => expect(update).toHaveBeenLastCalledWith(7, { code: 'DB1.DBD4', rev: 5 }));
    });

    it('asks before changing the unit of a tag in use, naming what uses it', async () => {
        vi.spyOn(tagsApi, 'usage').mockResolvedValue([{ kind: 'synoptic', id: 1, name: 'Centrale' }, { kind: 'alarm', id: 2, name: 'high' }]);
        const ask = vi.spyOn(confirm, 'confirmAction').mockResolvedValue(false);
        const update = vi.spyOn(tagsApi, 'update');
        form(SAVED);
        type('tag-eu_unit', 'kPa');
        click(/^salva/i);
        await waitFor(() => expect(ask).toHaveBeenCalled());
        expect(ask.mock.calls[0][0].description).toContain('Sinottici: Centrale; Allarmi: ');
        expect(update).not.toHaveBeenCalled();
    });
});

describe('writing a value', () => {
    const write = (tag: Tag, value: unknown, driver = 'S7') => show(<TagWriteDialog tag={tag} driver={driver} live={{ value, quality: 0, timestamp: 1 }} onClose={() => {}} />);

    it('says what the device holds once it has confirmed', async () => {
        const send = vi.spyOn(tagsApi, 'writeTag').mockResolvedValue({ confirmed: true, read_back: 5.5 });
        write(SAVED, 6.2);
        type('tag-write-value', '5,5');
        click('Scrivi sul dispositivo');
        expect((await screen.findByRole('status')).textContent).toBe('Il dispositivo ha confermatoAdesso contiene 5,5 bar.');
        expect(send).toHaveBeenCalledWith(7, 5.5);
    });

    it('does not call confirmed what was only sent, nor refused what had no answer', async () => {
        const send = vi.spyOn(tagsApi, 'writeTag').mockResolvedValue({ confirmed: false, code: 'not_confirmed' });
        write(SAVED, 6.2);
        click('Scrivi sul dispositivo');
        expect((await screen.findByRole('alert')).textContent).toContain('Inviato, senza conferma');
        send.mockRejectedValue(new AxiosError('timeout', 'ECONNABORTED'));
        click('Scrivi sul dispositivo');
        await waitFor(() => expect(send).toHaveBeenCalledTimes(2));
        expect((await screen.findByRole('alert')).textContent).toContain('Inviato, senza conferma');
    });

    it('says who refused and why', async () => {
        vi.spyOn(tagsApi, 'writeTag').mockRejectedValue(refusal(409, { code: 'interlock_blocked', error: 'blocked', interlock: 'Porta forno', reason: 'La porta è aperta' }));
        write(SAVED, 6.2);
        click('Scrivi sul dispositivo');
        expect((await screen.findByRole('alert')).textContent).toBe('Bloccato da un interbloccoPorta forno: La porta è aperta');
        vi.spyOn(tagsApi, 'writeTag').mockRejectedValue(refusal(403, { code: 'write_admin_only', error: 'only an administrator may write this tag' }));
        click('Scrivi sul dispositivo');
        await waitFor(() => expect(screen.getByRole('alert').textContent).toBe('Possono scriverlo solo gli amministratori'));
    });

    it('does not blame the device for a refusal of the driver', async () => {
        vi.spyOn(tagsApi, 'writeTag').mockRejectedValue(refusal(409, { code: 'write_failed', error: 'the configuration has just changed: write it again' }));
        write(SAVED, 6.2);
        click('Scrivi sul dispositivo');
        expect((await screen.findByRole('alert')).textContent).toBe('Non scrittothe configuration has just changed: write it again');
    });

    it('does not send what is out of the limits, and offers the states by name', async () => {
        const send = vi.spyOn(tagsApi, 'writeTag').mockResolvedValue({ confirmed: true });
        write({ ...SAVED, write_min: 2, write_max: 8 }, 6.2);
        expect(screen.getByText('Da 2 bar a 8 bar')).toBeTruthy();
        type('tag-write-value', '9');
        click('Scrivi sul dispositivo');
        expect(screen.getByRole('alert').textContent).toBe('Da 2 a 8.');
        expect(send).not.toHaveBeenCalled();
        cleanup();
        write({ ...SAVED, data_type: 'INT', value_labels: { 0: 'Fermo', 1: 'In marcia' } }, 0);
        expect(within(field('tag-write-value')).getByText('In marcia (1)')).toBeTruthy();
        type('tag-write-value', '1');
        click('Scrivi sul dispositivo');
        await waitFor(() => expect(send).toHaveBeenCalledWith(7, 1));
    });
});

it('names what uses the tag, and shows the kind of a use it does not know', async () => {
    vi.spyOn(tagsApi, 'usage').mockResolvedValue([
        { kind: 'new_module', name: 'tag_id' }, { kind: 'legal_hold', id: 3, name: 'Causa 12' }, { kind: 'batch_recipe', id: 4, name: 'Lager v2' },
    ]);
    show(<TagUsage tagId={7} />);
    expect((await screen.findByRole('link', { name: 'Lager v2' })).getAttribute('href')).toBe('/batch-recipes/4');
    expect(screen.getAllByRole('term').map((x) => `${x.textContent}: ${x.nextElementSibling?.textContent}`))
        .toEqual(['Ricette master: Lager v2', 'Blocchi legali: Causa 12', 'Altre configurazioni: new_module (tag_id)']);
});

it('forces a value for a time, with a reason', async () => {
    const force = vi.spyOn(tagsApi, 'force').mockResolvedValue(SAVED);
    show(<TagForceDialog tag={SAVED} live={{ value: 6.2, quality: 0, timestamp: 1 }} onClose={() => {}} onChanged={() => {}} />);
    type('tag-force-value', '5');
    click('Forza il valore');
    expect(screen.getByRole('alert').textContent).toContain('Scrivi il motivo');
    type('tag-force-reason', 'Taratura');
    type('tag-force-minutes', '240');
    click('Forza il valore');
    await waitFor(() => expect(force).toHaveBeenCalledWith(7, 5, 'Taratura', 240));
});

const add = (name: string) => {
    fireEvent.keyDown(screen.getByRole('button', { name: 'Aggiungi un campo da cambiare' }), { key: 'Enter' });
    fireEvent.click(screen.getByRole('menuitem', { name }));
};

it('changes many tags after showing what will change', async () => {
    const send = vi.spyOn(tagsApi, 'updateMany').mockResolvedValue({ updated: 1 });
    const many = [SAVED, { ...SAVED, id: 8, eu_decimals: 1 }, { ...SAVED, id: 9, data_type: 'BOOL' as const }];
    show(<TagBulkDialog onGone={() => {}} tags={many} onClose={() => {}} onDone={() => {}} />);
    add('Decimali');
    expect(screen.getByText('Adesso: 2 in 1 tag, 1 in 1 tag')).toBeTruthy();
    type('bulk-eu_decimals', '1');
    click('Controlla');
    expect(screen.getByText(/1 tag resta com/)).toBeTruthy();
    click('Cambia 1 tag');
    await waitFor(() => expect(send).toHaveBeenCalledWith([7], { eu_decimals: 1 }));
});

it('says which of many tags cannot be changed, and why', async () => {
    vi.spyOn(tagsApi, 'updateMany').mockRejectedValue(refusal(400, { error: 'Pressione aria: the lowest value…', code: 'not_above', field: 'write_max' }));
    show(<TagBulkDialog onGone={() => {}} tags={[SAVED]} onClose={() => {}} onDone={() => {}} />);
    add('Scrittura min');
    type('bulk-write_min', '90');
    click('Controlla');
    click('Cambia 1 tag');
    expect((await screen.findByRole('alert')).textContent).toBe("Nessun tag è stato modificato: Pressione aria, Scrittura max: deve essere più grande dell'altro limite");
});

it('leaves out of a bulk change the tags that somebody else has deleted', async () => {
    vi.spyOn(tagsApi, 'updateMany').mockRejectedValue(refusal(404, { error: '1 of the tags are not there', missing: [8] }));
    const gone = vi.fn();
    show(<TagBulkDialog onGone={gone} tags={[SAVED, { ...SAVED, id: 8 }]} onClose={() => {}} onDone={() => {}} />);
    add('Decimali');
    type('bulk-eu_decimals', '1');
    click('Controlla');
    click('Cambia 2 tag');
    expect((await screen.findByRole('alert')).textContent).toContain('1 dei tag scelti non esiste più');
    expect(gone).toHaveBeenCalledWith([8]);
});

describe('tag alarms', () => {
    it('reads the limit as the other numbers of a tag', async () => {
        vi.spyOn(tagsApi, 'getCurrentValue').mockRejectedValue(new Error('none'));
        vi.spyOn(alarmWorkflowApi, 'policies').mockResolvedValue([]);
        vi.spyOn(rulesApi, 'list').mockResolvedValue([]);
        vi.spyOn(tagsApi, 'getTagAlarms').mockResolvedValue([{ tag_id: 7, alarm_type: 'high', threshold: 80.5, deadband: 0, delay_seconds: 5, severity: 'warning', message: '', enabled: true }]);
        const save = vi.spyOn(tagsApi, 'saveTagAlarms').mockResolvedValue(undefined);
        show(<TagAlarmsTab tagId={7} dataType="REAL" />);
        fireEvent.click(await screen.findByRole('button', { expanded: false }));
        expect((document.getElementById('al-threshold') as HTMLInputElement).value).toBe('80,5');
        type('al-threshold', '1.500');
        click('Salva allarmi');
        expect(screen.getByRole('alert').textContent).toContain('Scrivi un numero');
        expect(save).not.toHaveBeenCalled();
        type('al-threshold', '1500,5');
        click('Salva allarmi');
        await waitFor(() => expect(save.mock.calls[0][1][0].threshold).toBe(1500.5));
    });

    it('does not offer to save a list it could not read', async () => {
        vi.spyOn(console, 'error').mockImplementation(() => {});
        vi.spyOn(tagsApi, 'getTagAlarms').mockRejectedValue(new Error('timeout'));
        vi.spyOn(tagsApi, 'getCurrentValue').mockRejectedValue(new Error('timeout'));
        vi.spyOn(alarmWorkflowApi, 'policies').mockResolvedValue([]);
        vi.spyOn(rulesApi, 'list').mockResolvedValue([]);
        show(<TagAlarmsTab tagId={7} dataType="REAL" />);
        expect(await screen.findByRole('alert')).toBeTruthy();
        expect(screen.queryByRole('button', { name: 'Salva allarmi' })).toBeNull();
    });
});

it('gives the driver its word on a value that is not good', async () => {
    vi.spyOn(gatewaysApi, 'diagnostics').mockResolvedValue({ driver: { problems: [{ tag_id: 7, message: 'connection refused' }] } } as Awaited<ReturnType<typeof gatewaysApi.diagnostics>>);
    show(<TagFormDialog editing={SAVED} gateway={GATEWAY} forecastAvailable={false} onClose={() => {}} onChanged={() => {}} live={{ value: 6.2, quality: 2, reason: 'comm_failure', timestamp: 1 }} />);
    expect(screen.getByText('Non risponde')).toBeTruthy();
    expect(await screen.findByText('connection refused')).toBeTruthy();
});

describe('writing a value by hand', () => {
    it.each([[0.0034, 0.0034], [Math.fround(71.28873), 71.28873], [123456789, 123456789], [0.1 + 0.2, 0.1 + 0.2]])(
        'confirming %f unchanged writes the same number', async (current, sent) => {
            const write = vi.spyOn(tagsApi, 'writeTag').mockReturnValue(new Promise(() => {}));
            const tag = { ...SAVED, data_type: 'REAL', scaling_enabled: false, write_min: null, write_max: null, eu_decimals: 1 } as Tag;
            show(<TagWriteDialog tag={tag} onClose={() => {}} live={{ value: current, quality: 0, timestamp: 1 }} />);
            fireEvent.click(screen.getByRole('button', { name: i18n.t('tagWrite.submit') }));
            await waitFor(() => expect(write).toHaveBeenCalledWith(7, sent));
        });
});
