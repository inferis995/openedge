import { useState } from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Dialog, DialogContent, DialogDescription, DialogTitle } from './dialog';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from './dropdown-menu';

function Example({ auto = false }: { auto?: boolean }) {
    const [open, setOpen] = useState(false);
    return (
        <>
            <button onClick={() => setOpen(true)}>Open</button>
            <DropdownMenu>
                <DropdownMenuTrigger>More</DropdownMenuTrigger>
                <DropdownMenuContent><DropdownMenuItem onSelect={() => setOpen(true)}>Help</DropdownMenuItem></DropdownMenuContent>
            </DropdownMenu>
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent>
                    <DialogTitle>Title</DialogTitle>
                    <DialogDescription>Text</DialogDescription>
                    {auto && <input aria-label="Name" autoFocus />}
                </DialogContent>
            </Dialog>
        </>
    );
}

/** A first dialog to choose, whose button opens a second one in its place. */
function Steps() {
    const [step, setStep] = useState(0);
    return (
        <>
            <button onClick={() => setStep(1)}>Import</button>
            {step === 1 && <Dialog open><DialogContent><DialogTitle>Choose</DialogTitle><DialogDescription>Text</DialogDescription><button onClick={() => setStep(2)}>Next</button></DialogContent></Dialog>}
            {step === 2 && <Dialog open onOpenChange={() => setStep(0)}><DialogContent><DialogTitle>File</DialogTitle><DialogDescription>Text</DialogDescription></DialogContent></Dialog>}
        </>
    );
}

async function close() {
    fireEvent.keyDown(await screen.findByRole('dialog'), { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
}

describe('a dialog that closes', () => {
    it.each([false, true])('gives the focus back to the button that opened it (with a field that takes it: %s)', async (auto) => {
        render(<Example auto={auto} />);
        const button = screen.getByText('Open');
        button.focus();
        fireEvent.click(button);
        await close();
        await waitFor(() => expect(document.activeElement).toBe(button));
    });

    it('goes back to where the first was opened from, when it took its place', async () => {
        render(<Steps />);
        const button = screen.getByText('Import');
        button.focus();
        fireEvent.click(button);
        const next = await screen.findByText('Next');
        next.focus();
        fireEvent.click(next);
        await screen.findByText('File');
        await close();
        await waitFor(() => expect(document.activeElement).toBe(button));
    });

    it('goes back to the button of the menu it was opened from', async () => {
        render(<Example />);
        const more = screen.getByText('More');
        more.focus();
        fireEvent.keyDown(more, { key: 'Enter' });
        fireEvent.click(await screen.findByRole('menuitem'));
        await close();
        await waitFor(() => expect(document.activeElement).toBe(more));
    });
});
