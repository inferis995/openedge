// The logic of the quality pages that does not need the server: what can be
// done to an NC or a CAPA in its state, whether a disposition adds up.
import type { Capa, CapaTransition, DispositionLine, NcAction, NcStatus, NonConformity, Severity } from '@/api/qualityNc';
import type { StatusTone } from '@/lib/status';

export interface QualityRole { manager: boolean; userId: number }

const FINAL: NcStatus[] = ['closed', 'cancelled'];

/** The actions offered on an NC, in the order of the buttons. */
export function ncActions(nc: Pick<NonConformity, 'status' | 'owner_id' | 'qty_affected' | 'lot_id'>, who: QualityRole): NcAction[] {
    if (FINAL.includes(nc.status)) return [];
    const owner = nc.owner_id === who.userId;
    const nothingToDispose = nc.qty_affected <= 0 && !nc.lot_id;
    const out: NcAction[] = [];
    if (who.manager) out.push('assign');
    if ((who.manager || owner) && nc.status === 'open') out.push('investigate');
    if (who.manager && nc.status === 'disposition') out.push('approve', 'reject');
    if ((who.manager || owner) && (nc.status === 'approved' || (nothingToDispose && (nc.status === 'open' || nc.status === 'investigating')))) {
        out.push('close');
    }
    if (who.manager && ['open', 'investigating', 'disposition'].includes(nc.status)) out.push('cancel');
    return out;
}

/** Whether a disposition may be proposed in this state, by this person. */
export function canPropose(nc: Pick<NonConformity, 'status' | 'owner_id'>, who: QualityRole): boolean {
    return (who.manager || nc.owner_id === who.userId) && ['open', 'investigating', 'disposition'].includes(nc.status);
}

/** A disposition's total and whether it matches the quantity affected. */
export function dispositionCheck(lines: DispositionLine[], qtyAffected: number): { sum: number; ok: boolean; missing: number } {
    const sum = lines.reduce((s, l) => s + (Number.isFinite(l.qty) ? l.qty : 0), 0);
    const ok = lines.length > 0 && lines.every((l) => l.qty >= 0) && (qtyAffected <= 0 || Math.abs(sum - qtyAffected) < 1e-6);
    return { sum, ok, missing: Math.round((qtyAffected - sum) * 1000) / 1000 };
}

/** What a disposition does to a lot, as the server will (the preview). */
export function lotPreview(lotQty: number, lines: DispositionLine[]): { after: number; status: 'scrapped' | 'returned' | 'quarantine' | 'released' } {
    const by = (d: string) => lines.filter((l) => l.decision === d).reduce((s, l) => s + l.qty, 0);
    const removed = Math.min(lotQty, by('scrap') + by('return_to_supplier'));
    const after = Math.max(0, lotQty - removed);
    if (after <= 0 && removed > 0) return { after: 0, status: by('scrap') > 0 ? 'scrapped' : 'returned' };
    if (by('rework') + by('repair') > 0) return { after, status: 'quarantine' };
    return { after, status: 'released' };
}

export const NC_TONE: Record<NcStatus, StatusTone> = {
    open: 'warning', investigating: 'info', disposition: 'warning', approved: 'info', closed: 'good', cancelled: 'neutral',
};

export const SEVERITY_TONE: Record<Severity, StatusTone> = { minor: 'info', major: 'warning', critical: 'critical' };

/** The next step of a CAPA, as the page suggests it. */
export function capaNext(c: Pick<Capa, 'status' | 'root_cause' | 'actions_open' | 'actions_done' | 'effectiveness_result' | 'effectiveness_due_at'>,
    now = Date.now()): CapaTransition | null {
    switch (c.status) {
        case 'open': return 'analyze';
        case 'analysis': return c.root_cause.trim() ? 'plan' : null;
        case 'actions': return c.actions_open === 0 && c.actions_done > 0 ? 'verify' : null;
        case 'verification':
            if (c.effectiveness_result === 'effective') return 'close';
            return !c.effectiveness_due_at || new Date(c.effectiveness_due_at).getTime() <= now ? 'effectiveness' : null;
        default: return null;
    }
}

export const CAPA_STEPS: { status: Capa['status']; d: string }[] = [
    { status: 'open', d: 'D1–D3' }, { status: 'analysis', d: 'D4' }, { status: 'actions', d: 'D5–D6' },
    { status: 'verification', d: 'D7' }, { status: 'closed', d: 'D8' },
];

export function money(v: number | undefined | null, currency = 'EUR', lang = 'it'): string {
    if (v === undefined || v === null || !Number.isFinite(v)) return '—';
    return new Intl.NumberFormat(lang === 'en' ? 'en-GB' : 'it-IT', { style: 'currency', currency }).format(v);
}
