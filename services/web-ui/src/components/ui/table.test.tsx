import { act, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './table';

const part = (text: string) => screen.getByText(text).closest('td')?.getAttribute('data-card');
const cells = () => Array.from(document.querySelectorAll('tbody td')).map((c) => c.getAttribute('data-card'));

function Orders({ machine, lead, menu = true }: { machine: string; lead?: boolean; menu?: boolean }) {
    return (
        <Table>
            <TableHeader>
                <TableRow>
                    {lead && <TableHead aria-label="Select" />}
                    <TableHead>Order</TableHead><TableHead>Machine</TableHead><TableHead>Status</TableHead>
                    <TableHead><span className="sr-only">Actions</span></TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                <TableRow>
                    {lead && <TableCell><input type="checkbox" /></TableCell>}
                    <TableCell>OP-1</TableCell><TableCell>{machine}</TableCell><TableCell>Running</TableCell>
                    <TableCell>{menu && <button type="button" aria-label="More"><svg /></button>}</TableCell>
                </TableRow>
            </TableBody>
        </Table>
    );
}

describe('a row as a card on a phone', () => {
    it('opens with the first column, its state and its menu', () => {
        render(<Orders machine="Press" lead />);
        expect(cells()).toEqual(['select', 'title', null, 'state', 'menu']);
        expect(screen.getByText('Press').getAttribute('data-label')).toBe('Machine');
    });

    it('leaves out a value that is missing, until it arrives', async () => {
        const { rerender } = render(<Orders machine="–" />);
        expect(part('–')).toBe('empty');
        await act(async () => { rerender(<Orders machine="Press" />); });
        expect(part('Press')).toBeNull();
    });

    it('leaves out the actions of a row that has none', () => {
        render(<Orders machine="Press" menu={false} />);
        expect(cells()).toEqual(['title', null, 'state', 'empty']);
    });

    it('takes a sentence across the table for what it is', () => {
        render(
            <Table>
                <TableHeader><TableRow><TableHead>Order</TableHead><TableHead>Status</TableHead></TableRow></TableHeader>
                <TableBody><TableRow><TableCell colSpan={2}>No orders</TableCell></TableRow></TableBody>
            </Table>,
        );
        expect(part('No orders')).toBeNull();
    });
});
