// One vulnerability of one asset (docs/modules/OT_ASSETS.md): what it is, how
// sure the match is, the remedy, and what to do with it.
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import type { VulnMatch } from '@/api/otAssets';
import { ConfidenceBadge, ExposureBadge, KevBadge, SeverityBadge } from '@/components/ot/common';
import type { VulnActions } from '@/components/ot/useVulnActions';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { StatusBadge } from '@/components/ui/status-badge';
import { fmtWhen } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';

export function VulnStatus({ m }: { m: VulnMatch }) {
    const { t } = useTranslation();
    const word = t(`ota.vuln.st.${m.status}`);
    // Waiting for a person: the only state that asks for a colour.
    return m.status === 'suggested' ? <StatusBadge tone="info">{word}</StatusBadge> : <span className={cn(m.status === 'dismissed' && 'text-muted-foreground')}>{word}</span>;
}

export function VulnDetail({ m, writer, actions, onAsset }: {
    m: VulnMatch;
    writer: boolean;
    actions: VulnActions;
    /** Under its row on the asset's own page: the row already says what it is and on which asset. */
    onAsset?: boolean;
}) {
    const { t } = useTranslation();
    const { decide, action, busy } = actions;
    const reasons = m.reasons.map((r) => t(`ota.reason.${r.code}`, { defaultValue: r.code })).join(', ');
    const buttons = writer && (
        <div className="flex flex-wrap items-center gap-2">
            {m.status === 'confirmed' && !m.action_id && <Button size={onAsset ? 'sm' : 'default'} disabled={busy} onClick={() => action(m)}>{t('ota.vuln.make_action')}</Button>}
            {m.status !== 'confirmed' && <Button size={onAsset ? 'sm' : 'default'} variant={m.status === 'suggested' ? 'default' : 'outline'} disabled={busy} onClick={() => decide(m, 'confirmed')}>{t('ota.vuln.confirm')}</Button>}
            {m.status !== 'dismissed' && <Button size={onAsset ? 'sm' : 'default'} variant="outline" disabled={busy} onClick={() => decide(m, 'dismissed')}>{t('ota.vuln.dismiss')}</Button>}
        </div>
    );
    return (
        <div className="text-sm">
            {onAsset ? m.kev && <p className="px-4 pb-3 text-status-critical">{t('ota.kev_sentence')}</p> : (
                <div className="space-y-2 p-4">
                    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
                        <span className="flex flex-wrap items-center gap-2"><SeverityBadge severity={m.severity} score={m.score} />{m.kev && <KevBadge />}</span>
                        <VulnStatus m={m} />
                    </div>
                    <h3 className="text-lg font-semibold leading-snug">{m.title || m.cve || m.tracking_id}</h3>
                    {m.kev && <p className="text-status-critical">{t('ota.kev_sentence')}</p>}
                </div>
            )}
            <DetailList columns={onAsset ? 2 : 1} className={cn('border-t px-4 py-2', onAsset && 'md:[&>*:nth-last-child(2):nth-child(odd)]:border-b-0')}>
                {!onAsset && <DetailItem label={t('ota.vuln.asset')}>
                    <Link className="text-primary hover:underline" to={`/ot/assets/${m.asset_id}`}>{m.asset_name}</Link>
                    <span className="block text-xs font-normal text-muted-foreground">{[m.vendor, m.model, m.firmware_version].filter(Boolean).join(' ')}</span>
                </DetailItem>}
                {!onAsset && <DetailItem label={t('ota.field.zone')}>{m.zone_name || <span className="font-normal text-muted-foreground">{t('ota.no_zone')}</span>}</DetailItem>}
                {!onAsset && <DetailItem label="CVE">{m.cve ? <span className="font-mono text-xs">{m.cve}</span> : <span className="font-normal text-muted-foreground">–</span>}</DetailItem>}
                <DetailItem label={t('ota.vuln.advisory')}><span className="font-mono text-xs">{m.tracking_id}</span><span className="block text-xs font-normal text-muted-foreground">{m.publisher}</span></DetailItem>
                <DetailItem label={t('ota.exposure')}><ExposureBadge value={m.exposure} plain /></DetailItem>
                <DetailItem label={t('ota.vuln.confidence')}><ConfidenceBadge value={m.confidence} /><span className="block text-xs font-normal text-muted-foreground">{reasons}</span></DetailItem>
                {m.decided_by && <DetailItem label={t(m.status === 'dismissed' ? 'ota.vuln.dismissed_by' : 'ota.vuln.confirmed_by')}>{m.decided_by}{m.decided_at && <span className="block text-xs font-normal text-muted-foreground">{fmtWhen(m.decided_at)}</span>}</DetailItem>}
                {m.action_id && <DetailItem label={t('ota.vuln.has_action')}><Link className="text-primary hover:underline" to="/assessments/actions">{t('ota.vuln.open_actions')}</Link></DetailItem>}
            </DetailList>
            <div className="space-y-3 border-t p-4">
                <h4 className="font-semibold">{t('ota.vuln.remediation')}</h4>
                {m.remediations.length === 0 ? <p className="text-muted-foreground">{t('ota.vuln.no_remediation')}</p> : (
                    <ul className="space-y-1">{m.remediations.map((r, i) => <li key={i} className="break-words">{r.details}</li>)}</ul>
                )}
                {buttons}
            </div>
        </div>
    );
}
