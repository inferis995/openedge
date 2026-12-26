import { beforeEach, expect, it, vi } from 'vitest';
import { AxiosError } from 'axios';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import { engineeringApi, type Template } from '@/api/engineering';
import * as confirm from '@/lib/confirm';
import { TemplateDialog } from './TemplateDialog';
import { parseTemplate, pointProblems, pointTag, saved, withTag } from './templatePoint';

const template: Template = {
    id: 1, key: 'ahu-1', name: 'AHU', equipment: 'ahu', protocol: 'MODBUS_TCP', points: [
        { role: 'supply_temp', name: '{name}_T', address: '{t}', data_type: 'INT', unit: '°C', scaling: { raw_min: 0, raw_max: 100, eu_min: 0, eu_max: 10 }, properties: { write_max: 80, scan_rate_ms: 500 } },
        { role: 'fan_command', name: '{name}_F', address: '{f}', data_type: 'BOOL', writable: true },
    ],
};

const editor = (onSaved = vi.fn()) => render(
    <MemoryRouter><TemplateDialog open canSave templates={[template]} chosen={template} onClose={vi.fn()} onSaved={onSaved} onDeleted={vi.fn()} /></MemoryRouter>,
);
const click = (name: string | RegExp) => fireEvent.click(screen.getByRole('button', { name }));
const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });

beforeEach(async () => {
    vi.restoreAllMocks();
    await i18n.changeLanguage('it');
});

it('keeps a tag field in its place in the point, or in the properties', () => {
    const [point] = template.points;
    expect(pointTag(point)).toMatchObject({ alias: '{name}_T', eu_unit: '°C', historize: true, scaling_enabled: true, scaling_eu_max: 10, scaling_clamp: true, write_access: 'none', write_max: 80, scan_rate_ms: 500 });

    const patch = { eu_decimals: 1, historize_max_interval_s: null, scaling_mode: 'sqrt', scaling_eu_max: 50, write_access: 'admin', value_labels: { 0: 'Off' }, scan_rate_ms: null, filter_s: 2 } as const;
    const next = withTag(point, patch);
    expect(next).toMatchObject({
        decimals: 1, writable: true, states: { 0: 'Off' }, scaling: { raw_max: 100, eu_max: 50 },
        properties: { write_max: 80, scan_rate_ms: null, filter_s: 2, scaling_mode: 'sqrt', write_access: 'admin', historize_max_interval_s: null },
    });
    expect(pointTag(next)).toEqual({ ...pointTag(point), ...patch });
    expect(withTag(next, { scaling_enabled: false, write_access: 'none' })).toMatchObject({ scaling: undefined, writable: false });
});

it('edits a point as a tag and saves the whole template', async () => {
    const save = vi.spyOn(engineeringApi, 'saveTemplate').mockResolvedValue(template);
    const onSaved = vi.fn();
    editor(onSaved);
    fireEvent.click(screen.getByRole('button', { name: 'Modifica AHU' }));
    fireEvent.click(screen.getByRole('button', { name: /\{name\}_T/ }));
    fireEvent.click(screen.getByRole('button', { name: /^Lettura/ }));
    expect(screen.getByLabelText<HTMLInputElement>('Lettura ogni').value).toBe('500');
    fireEvent.change(screen.getByLabelText('Lettura ogni'), { target: { value: '10' } });
    fireEvent.click(screen.getByRole('button', { name: 'Torna al modello' }));

    fireEvent.click(screen.getByRole('button', { name: 'Salva modello' }));
    expect(save).not.toHaveBeenCalled();
    fireEvent.click(within(screen.getByText('Da correggere').closest('button')!).getByText('{name}_T'));
    expect(screen.getByText('Da 50 a 86400000.')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('Lettura ogni'), { target: { value: '2000' } });
    fireEvent.click(screen.getByRole('button', { name: 'Torna al modello' }));
    fireEvent.click(screen.getByRole('button', { name: 'Salva modello' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith('ahu-1'));
    expect(save.mock.calls[0][0].points[0]).toMatchObject({ role: 'supply_temp', properties: { write_max: 80, scan_rate_ms: 2000 } });
    expect(save.mock.calls[0][0].points[1]).toEqual(template.points[1]);
});

it('says what the server refuses, point by point', async () => {
    vi.spyOn(engineeringApi, 'saveTemplate').mockRejectedValue(new AxiosError('', '', undefined, null, {
        status: 400, statusText: '', headers: {}, config: {} as never,
        data: { error: 'invalid template', problems: [{ line: 0, field: 'points[1].alarms', code: 'threshold_required', value: 'high' }, { line: 0, field: 'key', code: 'bad_key', value: 'AHU 1' },
            { line: 0, field: 'points[0].scan_rate_ms', code: 'out_of_range', min: 50, max: 1000, value: 'scan_rate_ms must be…' }, { line: 0, field: 'points[0].properties', code: 'invalid', value: 'it has no such thing' }] },
    }));
    editor();
    fireEvent.click(screen.getByRole('button', { name: 'Modifica AHU' }));
    fireEvent.click(screen.getByRole('button', { name: 'Salva modello' }));
    expect(await screen.findByText('Punto 2, Allarmi: manca la soglia')).toBeTruthy();
    expect(screen.getByText(/^Codice: «AHU 1» non va bene/)).toBeTruthy();
    expect(screen.getByText('Punto 1, Lettura ogni: da 50 a 1000')).toBeTruthy();
    expect(screen.getByText('Punto 1, Impostazioni: il server non lo accetta: it has no such thing')).toBeTruthy();
});

it('takes a pasted address written as a number, and refuses what it cannot check', () => {
    const text = (point: object) => JSON.stringify({ key: 7, name: 'Pompa', points: [{ role: 'speed', name: 12, data_type: 'INT', json_path: 3, ...point }] });
    const tp = parseTemplate(text({ address: 40001 }))!;
    expect(tp).toMatchObject({ key: '7', equipment: '', points: [{ name: '12', address: '40001', json_path: '3' }] });
    expect(pointProblems(tp.points[0], tp.points)).toBeNull();
    expect(parseTemplate(text({ haystack: 'motor, run', states: { 0: 0 } }))!.points[0]).toMatchObject({ haystack: ['motor', 'run'], states: { 0: '0' } });
    expect(parseTemplate(text({ alarms: 'high' }))).toBeNull();
    expect(parseTemplate('{"points": 3}')).toBeNull();
});

it('does not bring back the conversion of a point that has none any more', () => {
    const point = { ...template.points[0], data_type: 'BOOL', scaling: { raw_min: NaN, raw_max: 1, eu_min: 0, eu_max: 1 } };
    expect(saved({ ...template, points: [point] }).points[0].scaling).toBeUndefined();
});

it('is not held back by a rhythm that the protocol does not have', () => {
    const point = { ...template.points[0], properties: { scan_rate_ms: 10 } };
    expect(pointProblems(point, [point], 'MODBUS_TCP')?.tag.scan_rate_ms).toBeTruthy();
    expect(pointProblems(point, [point], 'MQTT')).toBeNull();
    expect(saved({ ...template, protocol: 'MQTT', points: [point] }).points[0].properties).toEqual({ scan_rate_ms: null });
});

it('wants the delay of an alarm in whole seconds', async () => {
    const save = vi.spyOn(engineeringApi, 'saveTemplate').mockResolvedValue(template);
    editor();
    click('Modifica AHU');
    click(/\{name\}_T/);
    click(/^Allarmi/);
    click('Aggiungi un allarme');
    type('Dopo', '2,5');
    click('Torna al modello');
    click('Salva modello');
    expect(save).not.toHaveBeenCalled();
    click(/Da correggere/);
    expect(screen.getByText('Scrivi un numero intero.')).toBeTruthy();
    type('Dopo', '3');
    click('Torna al modello');
    click('Salva modello');
    await waitFor(() => expect(save.mock.calls[0][0].points[0].alarms).toMatchObject([{ delay_s: 3 }]));
});

it('asks before it takes the place of another template, and not of its own', async () => {
    const ask = vi.spyOn(confirm, 'confirmAction').mockResolvedValue(false);
    vi.spyOn(engineeringApi, 'draft').mockResolvedValue({ ...template, id: undefined, name: 'AHU Modbus' });
    const save = vi.spyOn(engineeringApi, 'saveTemplate').mockImplementation(async (tp) => ({ ...tp, key: tp.key.toLowerCase() }));
    editor();
    click('Crea bozza');
    fireEvent.click(await screen.findByRole('button', { name: 'Salva modello' }));
    await waitFor(() => expect(ask).toHaveBeenCalledTimes(1));
    expect(ask.mock.calls[0][0].title).toBe('Sostituire il modello AHU?');
    expect(save).not.toHaveBeenCalled();
    type('Codice', 'AHU-2');
    click('Salva modello');
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Salva modello' }).disabled).toBe(false));
    click('Salva modello');
    await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
    expect(ask).toHaveBeenCalledTimes(1);
});

it('deletes the template that was opened, whatever its code says now', async () => {
    const ask = vi.spyOn(confirm, 'confirmAction').mockResolvedValue(true);
    const remove = vi.spyOn(engineeringApi, 'deleteTemplate').mockResolvedValue({});
    editor();
    click('Modifica AHU');
    type('Nome', 'Altro');
    type('Codice', 'altro');
    click(/^Altro/);
    click('Elimina il modello');
    await waitFor(() => expect(remove).toHaveBeenCalledWith('ahu-1'));
    expect(ask.mock.calls[0][0].title).toBe('Eliminare il modello AHU?');
});

it('opens the form on a pasted template without a name', () => {
    const save = vi.spyOn(engineeringApi, 'saveTemplate');
    editor();
    click('Incolla un JSON');
    type('Modello in formato JSON', JSON.stringify({ ...template, name: undefined }));
    click('Salva modello');
    expect(save).not.toHaveBeenCalled();
    expect(screen.getByLabelText('Nome').getAttribute('aria-invalid')).toBe('true');
    click(/^Altro/);
    expect(screen.queryByRole('button', { name: 'Elimina il modello' })).toBeNull();
});
