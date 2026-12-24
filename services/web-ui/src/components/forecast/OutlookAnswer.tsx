import { useTranslation } from 'react-i18next';
import { AlertTriangle, ShieldCheck, ShieldQuestion } from 'lucide-react';
import type { AskKind, Outlook, OutlookTrust } from '@/api/outlook';
import { Badge } from '@/components/ui/badge';
import { OutlookChart } from '@/components/forecast/OutlookChart';
import { TRUST_VARIANT, dayText, tell, trustText } from '@/lib/outlookUi';
import { cn } from '@/lib/utils';

export function TrustBadge({ trust }: { trust?: OutlookTrust }) {
    const { t } = useTranslation();
    if (!trust) return null;
    const Icon = trust === 'low' ? AlertTriangle : trust === 'medium' ? ShieldQuestion : ShieldCheck;
    return <Badge variant={TRUST_VARIANT[trust]} title={t(`outlook.trust_${trust}_hint`)}><Icon />{t(`outlook.trust_${trust}`)}</Badge>;
}

/** An answer: what, when or how much in large, the sentence under it, the drawing, and how far to trust it. */
export function OutlookAnswer({ kind, answer, unit, now, compact }: {
    kind: AskKind; answer: Outlook; unit: string; now: number; compact?: boolean;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const told = tell(kind, answer, unit, t, lang, now);
    return (
        <div className="space-y-3">
            <div className="flex items-start justify-between gap-3">
                <p className={cn('text-xl font-semibold leading-tight', told.tone === 'attention' && 'text-status-warning', told.tone === 'quiet' && 'text-muted-foreground')}>
                    {told.headline}
                </p>
                <TrustBadge trust={answer.trust} />
            </div>
            {told.details.length > 0 && (
                <ul className="space-y-0.5 text-sm text-muted-foreground">
                    {told.details.map(d => <li key={d}>{d}</li>)}
                </ul>
            )}
            <OutlookChart answer={answer} unit={unit} now={now} compact={compact} />
            {!!answer.skipped && (
                <p className="text-xs text-muted-foreground">
                    {t(answer.direction === 'up' ? 'outlook.skipped_drops' : 'outlook.skipped_rises', {
                        count: answer.skipped, when: answer.last_skipped ? dayText(answer.last_skipped, lang, now) : '—',
                    })}
                </p>
            )}
            {answer.trust && <p className="text-xs text-muted-foreground">{trustText(answer, t, lang)}</p>}
        </div>
    );
}
