import { useTranslation } from 'react-i18next';
import type { AuditEntry } from '@/api/compliance';
import { auditActionName } from '@/components/settings/auditActions';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { StatusBadge } from '@/components/ui/status-badge';
import { auditChange, auditReason, auditValue } from './auditRecord';
import Hash from './Hash';

const written = (v: unknown) => (typeof v === 'string' ? v : JSON.stringify(v, null, 2));

/** One record of the trail, whole: who, when, what, the values, and its place in the chain. */
export default function AuditRecordDialog({ record: r, onClose }: { record: AuditEntry | null; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const at = (iso: string, utc?: boolean) => new Date(iso).toLocaleString(i18n.language, { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit', ...(utc ? { timeZone: 'UTC' } : {}) });
    const change = r && auditChange(r);
    const fields = Object.entries(r?.details ?? {});
    return (
        <Dialog open={r !== null} onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="sm:max-w-2xl">
                {r && change && (
                    <>
                        <DialogHeader>
                            <DialogTitle>{t('compliance.audit.record', { seq: r.seq })}</DialogTitle>
                            <DialogDescription>{auditActionName(r.action, t) ?? r.action}</DialogDescription>
                        </DialogHeader>
                        <DetailList>
                            <DetailItem label={t('compliance.when')}>
                                {at(r.at)}<span className="block text-xs font-normal text-muted-foreground">{t('compliance.audit.in_utc', { at: at(r.at, true) })}</span>
                            </DetailItem>
                            <DetailItem label={t('compliance.audit.user')}>{r.username || t('auditPage.system')}</DetailItem>
                            <DetailItem label={t('compliance.audit.outcome')}>
                                {r.success ? t('compliance.audit.succeeded') : <StatusBadge tone="critical">{t('compliance.audit.failed')}</StatusBadge>}
                            </DetailItem>
                            <DetailItem label={t('compliance.audit.before')}>{change.before && auditValue(r.action, change.before, t)}</DetailItem>
                            <DetailItem label={t('compliance.audit.after')}>{change.after && auditValue(r.action, change.after, t)}</DetailItem>
                            <DetailItem label={t('compliance.audit.reason')}>{auditReason(r)}</DetailItem>
                            <DetailItem label={t('auditPage.code')}><code className="break-all font-mono text-xs font-normal">{r.action}</code></DetailItem>
                            <DetailItem label={t('auditPage.col_ip')}>{r.ip_address && <code className="font-mono text-xs font-normal">{r.ip_address}</code>}</DetailItem>
                        </DetailList>
                        {fields.length > 0 && (
                            <section>
                                <h3 className="text-sm font-semibold">{t('compliance.audit.details')}</h3>
                                <DetailList>
                                    {fields.map(([k, v]) => (
                                        <DetailItem key={k} label={<code className="font-mono text-xs">{k}</code>}>
                                            <span className="whitespace-pre-wrap font-normal [overflow-wrap:anywhere]">{written(v)}</span>
                                        </DetailItem>
                                    ))}
                                </DetailList>
                            </section>
                        )}
                        <section className="space-y-2 text-sm">
                            <h3 className="font-semibold">{t('compliance.audit.place')}</h3>
                            <div><p className="text-xs text-muted-foreground">{t('compliance.audit.prev_hash')}</p><Hash value={r.prev_hash} full /></div>
                            <div><p className="text-xs text-muted-foreground">{t('compliance.audit.this_hash')}</p><Hash value={r.hash} full /></div>
                            {r.pre_existing && <p className="text-muted-foreground">{t('compliance.audit.pre_existing')}</p>}
                        </section>
                    </>
                )}
            </DialogContent>
        </Dialog>
    );
}
