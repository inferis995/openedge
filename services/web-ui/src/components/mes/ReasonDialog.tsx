import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Field } from '@/components/mes/common';
import { cn } from '@/lib/utils';

export interface ReasonAsk {
    title: string;
    description?: string;
    confirm: string;
    /** Without one it cannot go on. */
    required?: boolean;
    destructive?: boolean;
    onConfirm: (reason: string) => void;
}

/** Asks why before something that stays in the story: a pause, a cancellation, an operation taken back. */
export function ReasonDialog({ ask, onClose, large }: { ask: ReasonAsk | null; onClose: () => void; large?: boolean }) {
    return (
        <Dialog open={!!ask} onOpenChange={(o) => !o && onClose()}>
            {ask && <Body ask={ask} onClose={onClose} large={large} />}
        </Dialog>
    );
}

function Body({ ask, onClose, large }: { ask: ReasonAsk; onClose: () => void; large?: boolean }) {
    const { t } = useTranslation();
    const [reason, setReason] = useState('');
    const big = large && 'h-14 px-5 text-lg max-sm:h-14 max-sm:text-lg';
    return (
        <DialogContent className="max-w-md">
            <form className="contents" onSubmit={(e) => { e.preventDefault(); if (ask.required && !reason.trim()) return; ask.onConfirm(reason.trim()); onClose(); }}>
                <DialogHeader>
                    <DialogTitle>{ask.title}</DialogTitle>
                    {ask.description && <DialogDescription>{ask.description}</DialogDescription>}
                </DialogHeader>
                <Field label={t('prod.why')} optional={!ask.required}>
                    <Input autoFocus maxLength={500} className={cn(big)} value={reason} onChange={(e) => setReason(e.target.value)} />
                </Field>
                <DialogFooter>
                    <Button type="button" variant="outline" className={cn(big)} onClick={onClose}>{t('prod.back')}</Button>
                    <Button type="submit" variant={ask.destructive ? 'destructive' : 'default'} className={cn(big)} disabled={ask.required && !reason.trim()}>{ask.confirm}</Button>
                </DialogFooter>
            </form>
        </DialogContent>
    );
}
