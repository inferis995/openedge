import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { PenLine, ShieldCheck } from '@/components/icons';

import { complianceApi } from '@/api/compliance';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { Badge } from '@/components/ui/badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';

/**
 * The electronic signatures of a record (or of the organization): printed
 * name, meaning, date and time in UTC and local, the record and the hash of
 * what was signed (21 CFR Part 11 §11.50).
 */
export default function SignaturesList({ recordType, recordId, compact }: { recordType?: string; recordId?: string; compact?: boolean }) {
    const { t } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const modules = useOrgModules(orgId);
    const on = !modules || modules.has('esignature');
    const { data: list = [] } = useQuery({
        enabled: on,
        queryKey: ['esign-signatures', recordType ?? '', recordId ?? ''],
        queryFn: () => complianceApi.signatures({ record_type: recordType, record_id: recordId }),
        refetchInterval: 30_000,
    });
    if (!on) return null;
    if (list.length === 0) {
        return compact ? null : <p className="text-sm text-muted-foreground">{t('compliance.signatures.none')}</p>;
    }
    return (
        <div className="overflow-x-auto rounded-md border">
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('compliance.signatures.signer')}</TableHead>
                        <TableHead>{t('compliance.sign.meaning')}</TableHead>
                        <TableHead>UTC</TableHead>
                        <TableHead>{t('compliance.signatures.local')}</TableHead>
                        {!recordType && <TableHead>{t('compliance.sign.record')}</TableHead>}
                        <TableHead>{t('compliance.signatures.action')}</TableHead>
                        <TableHead>{t('compliance.sign.reason')}</TableHead>
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {list.map((s) => (
                        <TableRow key={s.id}>
                            <TableCell className="whitespace-nowrap"><PenLine size={16} className="mr-1 inline" /><strong>{s.printed_name}</strong> <span className="text-muted-foreground">({s.username})</span>
                                {s.mfa && <ShieldCheck size={16} className="ml-1 inline text-status-good" aria-label="MFA" />}</TableCell>
                            <TableCell><Badge variant="outline">{t(`compliance.meaning.${s.meaning}`)}</Badge></TableCell>
                            <TableCell className="whitespace-nowrap font-mono text-xs">{s.signed_at.replace('T', ' ').replace(/\.\d+Z$|Z$/, '')}</TableCell>
                            <TableCell className="whitespace-nowrap font-mono text-xs">{s.local_time} {s.time_zone}</TableCell>
                            {!recordType && <TableCell className="font-mono text-xs" title={s.record_hash}>{s.record_type} #{s.record_id}</TableCell>}
                            <TableCell className="font-mono text-xs">{s.action}</TableCell>
                            <TableCell className="max-w-xs truncate">{s.reason}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </div>
    );
}
