import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ShieldAlert, ShieldCheck } from 'lucide-react';
import { mesApi, type Lot } from '@/api/mes';
import { qualityApi } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { useIsQuality } from '@/hooks/useIsQuality';
import { useOrgModules } from '@/hooks/useOrgModules';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import type { StatusTone } from '@/lib/status';

const TONE: Record<string, StatusTone> = {
    available: 'good', released: 'good', quarantine: 'warning', blocked: 'critical', scrapped: 'critical', returned: 'neutral', consumed: 'neutral',
};

/**
 * A lot's state on the traceability page, and what quality does with it:
 * put it in quarantine (which opens its NC when the organization wants it)
 * and the NCs open on it. Releasing a lot held by an NC is the NC's
 * disposition, so it is offered only when no NC holds it, and to quality.
 */
export default function LotQualityBar({ lot }: { lot: Lot }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { user } = useAuthStore();
    const mods = useOrgModules(user?.org_id);
    const nc = !mods || mods.has('quality_nc');
    const open = useQuery({ queryKey: ['qnc-list', 'lot', lot.id], queryFn: () => qualityApi.list({ lot_id: lot.id, status: 'open,investigating,disposition,approved' }), enabled: nc });
    const held = (open.data ?? []).length > 0;
    const quality = useIsQuality();
    const move = useMutation({
        mutationFn: (status: string) => mesApi.saveLot({ id: lot.id, code: lot.code, item: lot.item, kind: lot.kind, quantity: lot.quantity, uom: lot.uom,
            supplier: lot.supplier, notes: lot.notes, status }),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['mes-lots'] }); qc.invalidateQueries({ queryKey: ['qnc-list'] }); },
        onError: (e) => showApiError(e, t('qnc.lot.failed')),
    });
    const quarantine = async () => {
        if (await confirmAction({ title: t('qnc.lot.quarantine_q', { code: lot.code }), description: nc ? t('qnc.lot.quarantine_hint') : undefined })) move.mutate('quarantine');
    };
    const status = lot.status ?? 'available';
    const inHold = status === 'quarantine' || status === 'blocked';
    return (
        <div className="flex flex-wrap items-center gap-2 rounded-md border p-2 text-sm">
            <ToneBadge tone={TONE[status] ?? 'neutral'}>{t(`customFields.state.${status}`, { defaultValue: status })}</ToneBadge>
            {(status === 'available' || status === 'released') && (
                <Button size="sm" variant="outline" className="gap-1" disabled={move.isPending} onClick={() => void quarantine()}><ShieldAlert className="h-4 w-4" aria-hidden />{t('qnc.lot.quarantine')}</Button>
            )}
            {inHold && !held && !quality && <span className="text-xs text-muted-foreground">{t('qnc.lot.quality_releases')}</span>}
            {inHold && !held && quality && (
                <Button size="sm" variant="outline" className="gap-1" disabled={move.isPending} onClick={() => move.mutate('released')}><ShieldCheck className="h-4 w-4" aria-hidden />{t('qnc.lot.release')}</Button>
            )}
            {nc && (open.data ?? []).map((n) => (
                <Link key={n.id} className="underline" to={`/quality/nc?nc=${n.id}`}>{n.number}</Link>
            ))}
            {held && <span className="text-xs text-muted-foreground">{t('qnc.lot.held_by_nc')}</span>}
        </div>
    );
}
