import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Copy, Printer } from 'lucide-react';
import { gs1Api, type Gs1Label } from '@/api/gs1';
import { mesApi, type Lot } from '@/api/mes';
import { formatApiError, showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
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
    const [dates, setDates] = useState({ production: lot?.production_date ?? '', expiry: lot?.expiry_date ?? '' });
    const saveDates = useMutation({
        // The other fields as they are; custom values untouched (absent), and
        // its state, which may have changed since the page read it.
        mutationFn: () => {
            if (!lot) throw new Error('no lot');
            const { custom: _custom, status: _status, ...rest } = lot;
            void _custom;
            void _status;
            return mesApi.saveLot({ ...rest, production_date: dates.production, expiry_date: dates.expiry });
        },
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['mes-lots'] });
            void qc.invalidateQueries({ queryKey: ['gs1-label'] });
            showApiSuccess(t('gs1.dates_saved'));
        },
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
            <DialogContent className="max-h-[92vh] max-w-2xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{target.kind === 'article' ? t('gs1.article_label', { code: target.code }) : t('gs1.lot_label', { code: target.lot.code })}</DialogTitle>
                    <DialogDescription>{t('gs1.label_desc')}</DialogDescription>
                </DialogHeader>
                {lot && (
                    <div className="grid gap-3 rounded-md border p-3 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
                        <div className="grid gap-1.5"><Label htmlFor="gs1-made">{t('gs1.production_date')}</Label>
                            <Input id="gs1-made" type="date" value={dates.production} onChange={(e) => setDates({ ...dates, production: e.target.value })} /></div>
                        <div className="grid gap-1.5"><Label htmlFor="gs1-exp">{t('gs1.expiry_date')}</Label>
                            <Input id="gs1-exp" type="date" value={dates.expiry} onChange={(e) => setDates({ ...dates, expiry: e.target.value })} /></div>
                        <Button variant="outline" disabled={saveDates.isPending} onClick={() => saveDates.mutate()}>{t('gs1.save_dates')}</Button>
                    </div>
                )}
                {problem ? (
                    <p role="alert" className="flex items-start gap-2 rounded-md border border-status-warning/50 bg-status-warning/10 px-3 py-2 text-sm">
                        <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden /> <span>{problem}<br /><span className="text-muted-foreground">{t('gs1.label_needs')}</span></span>
                    </p>
                ) : (
                    <QueryState isLoading={isLoading} error={null} onRetry={() => void refetch()}>
                        {label && (
                            <div className="space-y-4">
                                {(label.warnings ?? []).map((w) => (
                                    <p key={w} role="status" className="rounded-md border border-status-warning/50 bg-status-warning/10 px-3 py-2 text-sm">{t('gs1.prefix_warning')} ({w})</p>
                                ))}
                                <div className="flex flex-wrap items-start gap-6">
                                    <img src={label.qr_png} alt={t('gs1.qr_alt')} className="size-44 rounded border bg-white p-1 [image-rendering:pixelated]" />
                                    <dl className="grid flex-1 grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm">
                                        {label.elements.map((e) => (
                                            <div key={e.ai} className="contents">
                                                <dt className="text-muted-foreground">({e.ai}) {t(`gs1.ai_title.${e.ai}`, { defaultValue: e.title })}</dt>
                                                <dd className="font-mono">{e.date ?? e.value}</dd>
                                            </div>
                                        ))}
                                    </dl>
                                </div>
                                {label.gs1_128_png ? (
                                    <img src={label.gs1_128_png} alt={t('gs1.linear_alt')} className="h-20 w-full max-w-lg rounded border bg-white object-contain p-1 [image-rendering:pixelated]" />
                                ) : (
                                    <p className="text-sm text-muted-foreground">{t('gs1.no_linear')}</p>
                                )}
                                <p className="break-all font-mono text-sm">{label.hri}</p>
                                <div className="flex items-center gap-2 text-xs text-muted-foreground">
                                    <span className="break-all">{label.digital_link}</span>
                                    <Button variant="ghost" size="icon" className="size-8 shrink-0" aria-label={t('gs1.copy_link')}
                                        onClick={() => { void navigator.clipboard?.writeText(label.digital_link); showApiSuccess(t('gs1.copied')); }}>
                                        <Copy className="size-4" />
                                    </Button>
                                </div>
                            </div>
                        )}
                    </QueryState>
                )}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.close')}</Button>
                    <Button className="gap-2" disabled={!label} onClick={() => label && printLabel(label, title, lines(label))}>
                        <Printer className="size-4" aria-hidden /> {t('gs1.print')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
