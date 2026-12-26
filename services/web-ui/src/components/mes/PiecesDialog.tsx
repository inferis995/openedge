// The pieces declared at the machine: what they are, how many on a keypad a
// glove can press, and for the scrap why.
import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { mesApi } from '@/api/mes';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Segmented } from '@/components/ui/filters';
import { fmtNum } from '@/lib/mesFormat';
import { typedQuantity, typeKey } from '@/lib/keypad';
import type { EntryDetails } from '@/lib/quantityEntry';
import { cn } from '@/lib/utils';

export type PieceKind = 'good' | 'scrap' | 'rework';
export interface PiecesAsk { kind: PieceKind; quantity?: number }

export const useScrapReasons = () => useQuery({ queryKey: ['mes-scrap-reasons'], queryFn: () => mesApi.scrapReasons(), staleTime: 60_000 });

const KEYS = ['7', '8', '9', '4', '5', '6', '1', '2', '3', ',', '0', '⌫'];

export function PiecesDialog({ ask, title, uom, busy, onClose, onEnter }: {
    ask: PiecesAsk | null; title: string; uom?: string; busy: boolean; onClose: () => void;
    onEnter: (good: number, scrap: number, details: EntryDetails) => void;
}) {
    return (
        <Dialog open={!!ask} onOpenChange={(o) => !o && onClose()}>
            {ask && <Body ask={ask} title={title} uom={uom} busy={busy} onClose={onClose} onEnter={onEnter} />}
        </Dialog>
    );
}

function Body({ ask, title, uom, busy, onClose, onEnter }: {
    ask: PiecesAsk; title: string; uom?: string; busy: boolean; onClose: () => void;
    onEnter: (good: number, scrap: number, details: EntryDetails) => void;
}) {
    const { t } = useTranslation();
    const [kind, setKind] = useState<PieceKind>(ask.kind);
    const [typed, setTyped] = useState(ask.quantity ? String(ask.quantity) : '');
    const [defect, setDefect] = useState<number | null>(null);
    const { data: reasons = [] } = useScrapReasons();
    const n = typedQuantity(typed);
    const send = () => {
        if (n <= 0) return;
        // Pieces reworked are among the good ones already counted.
        onEnter(kind === 'good' ? n : 0, kind === 'scrap' ? n : 0,
            kind === 'rework' ? { rework: n } : kind === 'scrap' && defect ? { defect_id: defect } : {});
        onClose();
    };
    return (
        <DialogContent className="max-h-[95dvh] max-w-2xl overflow-y-auto">
            <DialogHeader><DialogTitle>{t('prod.pieces.title')}</DialogTitle><DialogDescription>{title}</DialogDescription></DialogHeader>
            <Segmented className="h-12 max-sm:h-12 [&>button]:text-base" label={t('prod.pieces.kind')} value={kind} onValueChange={setKind}
                options={(['good', 'scrap', 'rework'] as const).map((k) => ({ value: k, label: t(`prod.pieces.${k}`) }))} />
            {kind === 'rework' && <p className="text-sm text-muted-foreground">{t('prod.pieces.rework_help')}</p>}
            <div className={cn('grid gap-5', kind === 'scrap' && reasons.length > 0 && 'sm:grid-cols-2')}>
                <div className="space-y-3">
                    <output aria-live="polite" className="flex h-16 items-baseline justify-end gap-2 rounded-md border bg-muted px-4 py-3">
                        <span className="text-3xl font-semibold leading-none">{typed || '0'}</span>{uom && <span className="text-lg text-muted-foreground">{uom}</span>}
                    </output>
                    <div className="grid grid-cols-3 gap-2" role="group" aria-label={t('prod.pieces.keypad')}>
                        {KEYS.map((k) => (
                            <Button key={k} type="button" variant="outline" className="h-14 text-2xl max-sm:h-14" aria-label={k === '⌫' ? t('prod.pieces.erase') : k}
                                onClick={() => setTyped((v) => typeKey(v, k))}>{k}</Button>
                        ))}
                    </div>
                </div>
                {kind === 'scrap' && reasons.length > 0 && (
                    <section aria-label={t('prod.pieces.why_scrap')} className="min-w-0 space-y-2">
                        <h3 className="text-base font-semibold">{t('prod.pieces.why_scrap')}</h3>
                        <div className="grid max-h-80 gap-2 overflow-y-auto">
                            {reasons.map((r) => (
                                <Button key={r.id} type="button" variant={defect === r.id ? 'default' : 'outline'} aria-pressed={defect === r.id}
                                    className="h-auto min-h-12 justify-start whitespace-normal py-2 text-left text-base" onClick={() => setDefect(defect === r.id ? null : r.id)}>{r.name}</Button>
                            ))}
                        </div>
                    </section>
                )}
            </div>
            <DialogFooter>
                <Button type="button" variant="outline" className="h-14 px-5 text-lg" onClick={onClose}>{t('common.cancel')}</Button>
                <Button type="button" className="h-14 px-5 text-lg" disabled={busy || n <= 0} onClick={send}>{t(`prod.pieces.record_${kind}`, { quantity: fmtNum(n, 3) })}</Button>
            </DialogFooter>
        </DialogContent>
    );
}
