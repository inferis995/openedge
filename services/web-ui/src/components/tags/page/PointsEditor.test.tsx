import { useState } from 'react';
import { beforeEach, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import i18n from '@/i18n';
import { LabelsEditor } from './LabelsEditor';
import { PointsEditor } from './PointsEditor';

let points: [number, number][];
const keep = (p: [number, number][]) => { points = p; };
function Editor({ start }: { start: [number, number][] }) {
    const [p, setP] = useState(start);
    return <PointsEditor points={p} unit="l" onChange={(next) => { keep(next); setP(next); }} />;
}
const cell = (n: number, column: 'letto' | 'del tag') => screen.getByLabelText(`Valore ${column} del punto ${n}`);

beforeEach(async () => { await i18n.changeLanguage('it'); });

it('changes, adds and removes a point', () => {
    render(<Editor start={[[0, 0], [100, 50]]} />);
    fireEvent.change(cell(2, 'del tag'), { target: { value: '62,5' } });
    expect(points).toEqual([[0, 0], [100, 62.5]]);
    fireEvent.click(screen.getByRole('button', { name: /aggiungi/i }));
    expect(points).toEqual([[0, 0], [100, 62.5], [NaN, NaN]]);
    fireEvent.click(screen.getAllByRole('button', { name: /togli/i })[2]);
    expect(points).toHaveLength(2);
});

it('takes two columns copied from a sheet', () => {
    render(<Editor start={[[0, 0], [100, 50]]} />);
    fireEvent.paste(cell(1, 'letto'), { clipboardData: { getData: () => '0\t0\n250\t12,5\n500\t40\n' } });
    expect(points).toEqual([[0, 0], [250, 12.5], [500, 40]]);
    fireEvent.paste(cell(1, 'letto'), { clipboardData: { getData: () => '7' } });
    expect(points).toHaveLength(3);
});

it('leaves empty a pasted figure with a thousands separator, rather than reading it a thousand times smaller', () => {
    render(<Editor start={[[0, 0], [100, 50]]} />);
    fireEvent.paste(cell(1, 'letto'), { clipboardData: { getData: () => '0\t0\n27.648\t1,234\n' } });
    expect(points).toEqual([[0, 0], [NaN, 1.234]]);
    expect((cell(2, 'letto') as HTMLInputElement).value).toBe('');
});

it('does not take a state of ten thousand for the one of ten', () => {
    let labels: Record<string, string> = {};
    render(<LabelsEditor labels={{ '1.234': 'Prima', '2': 'Dopo' }} onChange={(l) => { labels = l; }} />);
    const value = (n: number) => screen.getByLabelText(`Valore dello stato ${n}`) as HTMLInputElement;
    expect(value(1).value).toBe('1,234');
    fireEvent.change(value(2), { target: { value: '10.000' } });
    expect(Object.keys(labels).map(Number)).toEqual([1.234, NaN]);
    fireEvent.change(value(2), { target: { value: '10000' } });
    expect(labels).toEqual({ '1.234': 'Prima', '10000': 'Dopo' });
});
