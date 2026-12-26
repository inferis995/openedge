import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Copy } from '@/components/icons';
import { gs1Api, type Gs1Label } from '@/api/gs1';
import { mesApi, type Lot } from '@/api/mes';
import { formatApiError, showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { rereadLots } from '@/lib/lots';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { IconButton } from '@/components/ui/icon-button';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Field } from '@/components/mes/common';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { QueryState } from '@/components/ui/page-state';
import { printLabel } from './printLabel';

type Target = { kind: 'article'; id: number; code: string } | { kind: 'lot'; lot: Lot };

/**
 * The GS1 label of an article (its GTIN) or of a lot (GTIN of its article,
 * production and expiry dates, lot code): the Digital Link QR code, the
 * GS1-128 barcode, the text under them, ready to print. A lot's dates can
 * be set here, since the label is where they are needed.
 */
export default function Gs1LabelDialog({ target, onClose }: { target: Target; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const key = target.kind === 'article' ? ['gs1-label', 'article', target.id] : ['gs1-label', 'lot', target.lot.id];
    const { data: label, isLoading, error, refetch } = useQuery({
        queryKey: key,
        queryFn: () => (target.kind === 'article' ? gs1Api.articleLabel(target.id) : gs1Api.lotLabel(target.lot.id)),
        retry: false,
    });
    const lot = target.kind === 'lot' ? (label?.lot ?? target.lot) : null;
    // Only the dates typed here: the others are the lot's, and stay as they are on the server.
    const [typed, setTyped] = useState<{ production_date?: string; expiry_date?: string }>({});
    const saveDates = useMutation({
        mutationFn: (change: { id: number } & typeof typed) => mesApi.saveLot(change),
        onSuccess: () => { rereadLots(qc); showApiSuccess(t('gs1.dates_saved')); },
        onError: (e) => showApiError(e, t('gs1.dates_failed')),
    });
    const title = target.kind === 'article' ? (label?.article?.name || target.code) : (label?.article?.name || target.lot.item);
    const lines = (l: Gs1Label) => {
        const out: string[] = [];
        if (l.article) out.push(`${t('gs1.article')}: ${l.article.code}`);
        if (l.lot) out.push(`${t('gs1.lot')}: ${l.lot.code}`);
        for (const e of l.elements) if (e.date) out.push(`${t(`gs1.ai_title.${e.ai}`, { defaultValue: e.title })}: ${e.date}`);
        return out;
    };
    const problem = error ? formatApiError(error).message : '';
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{target.kind === 'article' ? t('gs1.article_label', { code: target.code }) : t('gs1.lot_label', { code: target.lot.code })}</DialogTitle>
                    <DialogDescription>{t('gs1.label_desc')}</DialogDescription>
                </DialogHeader>
                {problem ? (
                    <Alert variant="warning">
                        <AlertTriangle aria-hidden />
                        <AlertDescription>{t('gs1.label_needs')}<br /><span className="text-muted-foreground">{problem}</span></AlertDescription>
                    </Alert>
                ) : (
                    <QueryState isLoading={isLoading} error={null} onRetry={() => void refetch()}>
                        {label && (
                            <div className="space-y-4">
                                {(label.warnings ?? []).map((w) => (
                                    <Alert key={w} variant="warning" role="status"><AlertDescription>{t('gs1.prefix_warning')} ({w})</AlertDescription></Alert>
                                ))}
                                {/* What gets printed, on the white of the paper, next to what it says. */}
                                <div className="grid gap-5 sm:grid-cols-[14rem_minmax(0,1fr)] sm:items-start">
                                    <div className="grid justify-items-center gap-3 rounded-md border bg-white p-3">
                                        <img src={label.qr_png} alt={t('gs1.qr_alt')} className="size-44 [image-rendering:pixelated]" />
                                        {label.gs1_128_png && <img src={label.gs1_128_png} alt={t('gs1.linear_alt')} className="h-16 w-full object-contain [image-rendering:pixelated]" />}
                                    </div>
                                    <div className="min-w-0 space-y-3">
                                        <dl className="divide-y text-sm">
                                            {label.elements.map((e) => (
                                                <div key={e.ai} className="flex flex-wrap justify-between gap-x-4 py-2">
                                                    <dt className="text-muted-foreground">{t(`gs1.ai_title.${e.ai}`, { defaultValue: e.title })} ({e.ai})</dt>
                                                    <dd className="break-all font-mono">{e.date ?? e.value}</dd>
                                                </div>
                                            ))}
                                        </dl>
                                        {!label.gs1_128_png && <p className="text-sm text-muted-foreground">{t('gs1.no_linear')}</p>}
                                        <p className="break-all font-mono text-xs">{label.hri}</p>
                                        <div className="flex items-center gap-2 text-xs text-muted-foreground">
                                            <span className="min-w-0 break-all font-mono">{label.digital_link}</span>
                                            <IconButton size="sm" icon={Copy} label={t('gs1.copy_link')}
                                                onClick={() => { void navigator.clipboard?.writeText(label.digital_link); showApiSuccess(t('gs1.copied')); }} />
                                        </div>
                                    </div>
                                </div>
                            </div>
                        )}
                    </QueryState>
                )}
                {lot && (
                    <div className="grid gap-4 border-t pt-4 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
                        <Field label={t('gs1.production_date')}>
                            <Input id="gs1-made" type="date" value={typed.production_date ?? lot.production_date ?? ''} onChange={(e) => setTyped({ ...typed, production_date: e.target.value })} />
                        </Field>
                        <Field label={t('gs1.expiry_date')}>
                            <Input id="gs1-exp" type="date" value={typed.expiry_date ?? lot.expiry_date ?? ''} onChange={(e) => setTyped({ ...typed, expiry_date: e.target.value })} />
                        </Field>
                        <Button variant="outline" disabled={saveDates.isPending || Object.keys(typed).length === 0} onClick={() => saveDates.mutate({ id: lot.id, ...typed })}>{t('gs1.save_dates')}</Button>
                    </div>
                )}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.close')}</Button>
                    <Button disabled={!label} onClick={() => label && printLabel(label, title, lines(label))}>{t('gs1.print')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
