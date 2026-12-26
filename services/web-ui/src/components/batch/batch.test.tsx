import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import { batchApi, type Batch, type PhaseRun, type Procedure } from '@/api/batch';
import { changeValue, groupChanges, groupPhases, keyOf, move, newUnitProcedure, orderedCommands, stagesOf, timerProgress } from '@/lib/batch';
import { BatchStateBadge, CommandBar, ConfirmDialog, ProcedureView } from './BatchParts';
import { NumInput, ValueText } from './NumInput';
import { problemText, typed, unreadable, UNREADABLE } from './text';

const phase = (key: string, seq: number, state: PhaseRun['state'], extra: Partial<PhaseRun> = {}): PhaseRun => ({
    id: seq, key, name: key.toUpperCase(), up_key: 'up1', up_name: 'Reattore', op_key: seq < 3 ? 'prep' : 'keep', op_name: seq < 3 ? 'Preparazione' : 'Mantenimento',
    seq, asset_id: 1, asset_name: 'R1', predecessors: [], state, download: 'none', run_seconds: 0, elapsed: 0, timed_out: false, records: {},
    definition: { key, name: key, complete: { mode: 'download' } }, waiting: false, ...extra,
});

const batch = (over: Partial<Batch> = {}): Batch => ({
    id: 9, code: 'L-1', recipe_id: 1, recipe_code: 'YOG', recipe_name: 'Yogurt', product: 'ART-Y', version_id: 3, version: 2, status: 'running',
    size: 100, uom: 'kg', units: { up1: 1 }, unit_names: { up1: 'R1' }, created_by: 'op', created_at: '2026-12-08T09:00:00Z', ebr_seq: 4, ebr_hash: 'ab'.repeat(32),
    allowed: ['hold', 'pause', 'stop', 'abort'], phases_done: 1, phases_total: 3, progress: 33.3, open_deviations: 0, prompts: 1,
    phases: [
        phase('load', 1, 'complete'),
        phase('heat', 2, 'running', { definition: { key: 'heat', name: 'heat', complete: { mode: 'confirm', prompt: 'Controlla la temperatura' },
            record: [{ key: 'ph', name: 'pH', min: 6, max: 8, required: true }] }, waiting: true }),
        phase('mix', 3, 'idle', { definition: { key: 'mix', name: 'mix', parallel: true, complete: { mode: 'timer', seconds: 10 } } }),
    ],
    parameters: [], ...over,
});

const wrap = (node: React.ReactNode) => render(
    <QueryClientProvider client={new QueryClient()}><MemoryRouter>{node}</MemoryRouter></QueryClientProvider>);

describe('batch logic', () => {
    it('orders the commands with the main one first', () => {
        expect(orderedCommands(['abort', 'hold', 'stop', 'pause'])).toEqual(['hold', 'pause', 'stop', 'abort']);
        expect(orderedCommands(['restart', 'abort', 'stop'])).toEqual(['restart', 'stop', 'abort']);
        expect(orderedCommands([])).toEqual([]);
    });

    it('says in the language of the page what a recipe still needs', async () => {
        await i18n.changeLanguage('it');
        const say = (s: string) => problemText(i18n.t, s);
        expect(say('the procedure needs at least one unit procedure')).toBe('Aggiungi almeno una procedura di unità');
        expect(say('unit procedure 1: an equipment class is required')).toBe('Procedura di unità 1: scegli la classe di apparecchiature');
        expect(say('unit procedure 1, operation 2, phase 3, on_hold 1: the equipment class has no tag "temp"'))
            .toBe('Procedura di unità 1, operazione 2, fase 3, valore alla sospensione 1: la classe di apparecchiature non ha il tag «temp»');
        expect(say('formula parameter 2 (acqua): min above max')).toBe('Parametro 2 della formula: il minimo è più alto del massimo');
        // Not known here: as the server wrote it.
        expect(say('unit procedure 1: something new')).toBe('unit procedure 1: something new');
        expect(say('at most 500 phases')).toBe('at most 500 phases');
    });

    it('groups phases into unit procedures and operations, parallel ones in one stage', () => {
        const g = groupPhases(batch().phases ?? []);
        expect(g.map((u) => u.name)).toEqual(['Reattore']);
        expect(g[0].ops.map((o) => [o.key, o.phases.map((p) => p.key)])).toEqual([['prep', ['load', 'heat']], ['keep', ['mix']]]);
        expect(stagesOf([{ k: 1 }, { k: 2, parallel: true }, { k: 3 }]).map((s) => s.length)).toEqual([2, 1]);
    });

    it('works out a timer from the elapsed time and a formula parameter', () => {
        const p = phase('t', 1, 'running', { elapsed: 5, definition: { key: 't', name: 't', complete: { mode: 'timer', seconds_param: 'hold' } } });
        expect(timerProgress(p, { hold: '20' })).toBe(25);
        expect(timerProgress({ ...p, state: 'complete' }, { hold: '20' })).toBe(100);
        expect(timerProgress(phase('x', 1, 'running'))).toBeNull();
    });

    it('makes keys from names, unique', () => {
        expect(keyOf('Riscaldamento a 80°C')).toBe('riscaldamento_a_80_c');
        expect(keyOf('Carico', ['carico'])).toBe('carico_2');
        expect(keyOf('3 vie')).toBe('x_3_vie');
    });

    it('builds a procedure: a unit procedure with an operation and a phase, moved', () => {
        const p: Procedure = { formula: [], materials: [], unit_procedures: [] };
        const up = newUnitProcedure(p, 'Reattore', 4);
        expect(up.equipment_class_id).toBe(4);
        expect(up.operations[0].phases).toHaveLength(1);
        expect(move(['a', 'b', 'c'], 0, 1)).toEqual(['b', 'a', 'c']);
        expect(move(['a', 'b'], 0, -1)).toEqual(['a', 'b']);
    });

    it('reads the changes between versions', () => {
        const g = groupChanges([{ path: 'batch_size', kind: 'changed', from: 100, to: 120 },
            { path: 'procedure.formula.temp.max', kind: 'changed', from: 90, to: 95 }]);
        expect(Object.keys(g)).toEqual(['batch_size', 'formula']);
        expect(changeValue({ a: 1 })).toBe('{"a":1}');
        expect(changeValue(undefined)).toBe('–');
    });
});

describe('batch components', () => {
    it('shows the procedure live, with the phase waiting for the operator', async () => {
        await i18n.changeLanguage('it');
        const onConfirm = vi.fn();
        wrap(<ProcedureView batch={batch()} onConfirm={onConfirm} />);
        expect(screen.getByTestId('phase-heat').dataset.state).toBe('running');
        expect(screen.getByTestId('phase-load').dataset.state).toBe('complete');
        expect(screen.getByText('Controlla la temperatura')).toBeTruthy();
        fireEvent.click(screen.getByTestId('confirm-heat'));
        expect(onConfirm).toHaveBeenCalledWith(expect.objectContaining({ key: 'heat' }));
        render(<BatchStateBadge state="held" />);
        expect(screen.getByText('Sospeso')).toBeTruthy();
    });

    it('asks before holding, with a reason, then sends the command', async () => {
        await i18n.changeLanguage('en');
        const spy = vi.spyOn(batchApi, 'command').mockResolvedValue(batch({ status: 'held', allowed: ['restart', 'stop', 'abort'] }));
        wrap(<CommandBar batch={batch()} />);
        expect(screen.queryByTestId('cmd-start')).toBeNull();
        fireEvent.click(screen.getByTestId('cmd-hold'));
        fireEvent.change(await screen.findByLabelText('Reason'), { target: { value: 'valve check' } });
        const holds = screen.getAllByRole('button', { name: 'Hold' });
        fireEvent.click(holds[holds.length - 1]);
        await waitFor(() => expect(spy).toHaveBeenCalledWith(9, 'hold', 'valve check'));
        spy.mockRestore();
    });

    it('pauses without asking', async () => {
        await i18n.changeLanguage('en');
        const spy = vi.spyOn(batchApi, 'command').mockResolvedValue(batch({ status: 'paused' }));
        wrap(<CommandBar batch={batch()} />);
        fireEvent.click(screen.getByTestId('cmd-pause'));
        await waitFor(() => expect(spy).toHaveBeenCalledWith(9, 'pause', ''));
        spy.mockRestore();
    });

    it('confirms a phase with its values, warning out of limits', async () => {
        await i18n.changeLanguage('en');
        const b = batch();
        const spy = vi.spyOn(batchApi, 'confirm').mockResolvedValue({ ...b, open_deviations: 1 });
        const onClose = vi.fn();
        wrap(<ConfirmDialog batch={b} phase={(b.phases ?? [])[1]} onClose={onClose} />);
        const confirm = screen.getByRole('button', { name: 'Confirm' });
        expect((confirm as HTMLButtonElement).disabled).toBe(true); // pH required
        fireEvent.change(screen.getByLabelText(/pH/), { target: { value: '9.1' } });
        expect(screen.getByText(/out of limits/)).toBeTruthy();
        fireEvent.click(confirm);
        await waitFor(() => expect(spy).toHaveBeenCalledWith(9, 'heat', { ph: '9.1' }, ''));
        await waitFor(() => expect(onClose).toHaveBeenCalled());
        spy.mockRestore();
    });
});

describe('the figures of a batch', () => {
    it('are read as the language of the page writes them, never as two', async () => {
        await i18n.changeLanguage('it');
        expect(['4,2', ' 0,5 ', '4.25', '', 'rosso', '007', '-'].map(typed)).toEqual(['4.2', '0.5', '4.25', '', 'rosso', '007', '-']);
        expect(['1.500', '-12.000', 'NaN'].map(typed)).toEqual([UNREADABLE, UNREADABLE, UNREADABLE]);
        expect(typed('1,500')).toBe('1.500');
        await i18n.changeLanguage('en');
        expect([typed('1,500'), typed('1.500')]).toEqual([UNREADABLE, '1.500']);
        await i18n.changeLanguage('it');
        expect(unreadable({ a: [{ quantity: 2 }], b: '1.5' })).toBe(false);
        expect(unreadable({ a: [{ quantity: NaN }] }) && unreadable([{ v: UNREADABLE }])).toBe(true);
    });

    it('keep the text while it is typed, and say what is wrong with it', async () => {
        await i18n.changeLanguage('it');
        const Both = () => {
            const [n, setN] = useState<number | null>(1.5);
            const [v, setV] = useState('2.50');
            return <><NumInput aria-label="n" value={n} onChange={setN} /><ValueText aria-label="v" value={v} onChange={setV} /><p>{`${n}|${v}`}</p></>;
        };
        render(<Both />);
        const [n, v] = [screen.getByLabelText<HTMLInputElement>('n'), screen.getByLabelText<HTMLInputElement>('v')];
        expect([n.value, v.value]).toEqual(['1,5', '2,5']);
        const type = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } });
        type(n, '0,');
        type(v, '0,');
        expect([n.value, v.value]).toEqual(['0,', '0,']);
        type(n, '0,60');
        type(v, '0,60');
        expect([n.value, v.value]).toEqual(['0,60', '0,60']);
        expect(screen.getByText('0.6|0.60')).toBeTruthy();
        type(n, '1.500');
        type(v, '1.500');
        for (const el of [n, v]) {
            expect([el.value, el.getAttribute('aria-invalid')]).toEqual(['1.500', 'true']);
            expect(el.title).toContain('senza separare le migliaia');
        }
        expect(screen.getByText('NaN|NaN')).toBeTruthy();
    });
});
