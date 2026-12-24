import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ScanLine } from '@/components/icons';
import { gs1Api, type Gs1Scan } from '@/api/gs1';
import type { Lot } from '@/api/mes';
import { formatApiError } from '@/lib/api-error-handler';
import { Input } from '@/components/ui/input';

/**
 * A field a barcode reader types into: a GS1 code (the Digital Link of a
 * QR code, a GS1-128 or DataMatrix with its separators, or the text in
 * brackets) is read on Enter, and the lot it names is opened.
 */
export default function Gs1ScanBox({ onLot }: { onLot: (lot: Lot) => void }) {
    const { t } = useTranslation();
    const [code, setCode] = useState('');
    const [result, setResult] = useState<{ scan?: Gs1Scan; error?: string } | null>(null);
    const read = useMutation({
        mutationFn: (c: string) => gs1Api.parse(c),
        onSuccess: (scan) => {
            setResult({ scan });
            if (scan.lot) onLot(scan.lot);
            setCode('');
        },
        onError: (e) => setResult({ error: formatApiError(e).message }),
    });
    const scan = result?.scan;
    return (
        <div className="space-y-1">
            <div className="relative">
                <ScanLine className="absolute left-3 top-3 size-4 text-muted-foreground" aria-hidden />
                <Input className="pl-9" value={code} placeholder={t('gs1.scan_placeholder')} aria-label={t('gs1.scan_label')}
                    onChange={(e) => setCode(e.target.value)}
                    onKeyDown={(e) => { if (e.key === 'Enter' && code.trim()) { e.preventDefault(); read.mutate(code); } }} />
            </div>
            {result?.error && <p role="alert" className="text-xs text-status-critical">{result.error}</p>}
            {scan && (
                <div role="status" className="rounded-md border bg-muted/30 px-3 py-2 text-xs">
                    <div className="font-mono">{scan.hri}</div>
                    <div className="text-muted-foreground">
                        {scan.article ? t('gs1.scan_article', { code: scan.article.code, name: scan.article.name }) : t('gs1.scan_no_article')}
                        {' · '}
                        {scan.lot ? t('gs1.scan_lot', { code: scan.lot.code }) : scan.elements.some((e) => e.ai === '10') ? t('gs1.scan_no_lot') : ''}
                    </div>
                </div>
            )}
        </div>
    );
}
