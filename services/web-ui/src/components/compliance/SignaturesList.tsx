import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { PenLine } from '@/components/icons';

import { complianceApi, type Signature } from '@/api/compliance';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { recordName } from './auditRecord';
import Hash from './Hash';
import PrintSheet from './PrintSheet';
import { usePrinting } from './usePrinting';

const None = () => <span className="text-muted-foreground">–</span>;
/** The server's own UTC time, to the second. */
const utc = (iso: string) => iso.replace('T', ' ').replace(/\.\d+Z$|Z$/, '');

/**
 * The electronic signatures of a record (or of the organization): printed
 * name, meaning, date and time in UTC and local, the record and the hash of
 * what was signed (21 CFR Part 11 §11.50). `compact`: under the record they
 * belong to, a line each, and nothing at all when there are none.
 */
export default function SignaturesList({ recordType, recordId, compact, empty }: {
    recordType?: string; recordId?: string; compact?: boolean;
    /** What to say when there are none. */
    empty?: { title: string; description?: string };
}) {
    const { t, i18n } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const modules = useOrgModules(orgId);
    const on = !modules || modules.has('esignature');
    const printing = usePrinting();
    const { data: list, error, refetch } = useQuery({
        enabled: on,
        queryKey: ['esign-signatures', recordType ?? '', recordId ?? ''],
        queryFn: () => complianceApi.signatures({ record_type: recordType, record_id: recordId }),
        refetchInterval: 30_000,
    });
    const { data: defs } = useQuery({ queryKey: ['esign-actions'], queryFn: complianceApi.actions, enabled: on && !compact, staleTime: 300_000 });
    if (!on) return null;
    const actionName = (key: string) => {
        const a = defs?.actions.find((x) => x.key === key);
        return a ? (i18n.language.startsWith('it') ? a.name_it : a.name_en) : key;
    };
    const meaning = (s: Signature) => t(`compliance.meaning.${s.meaning}`, { defaultValue: s.meaning });
    if (compact) {
        if (!list?.length) return null;
        return (
            <ul className="space-y-1 text-sm">
                {list.map((s) => (
                    <li key={s.id} className="flex items-start gap-2">
                        <PenLine size={16} className="mt-0.5 shrink-0 text-muted-foreground" aria-hidden />
                        <span>{t('compliance.signatures.line', { name: s.printed_name, user: s.username, meaning: meaning(s).toLowerCase(), at: s.local_time, zone: s.time_zone })}{s.reason && <span className="block text-muted-foreground">{s.reason}</span>}</span>
                    </li>
                ))}
            </ul>
        );
    }
    if (!list) return error ? <ErrorState error={error} onRetry={() => void refetch()} /> : <PageSkeleton variant="table" rows={4} />;
    if (list.length === 0) {
        return (
            <div className="rounded-lg border bg-card">
                <EmptyState icon={PenLine} title={empty?.title ?? t('compliance.signatures.none')} description={empty ? empty.description : t('compliance.signatures.none_hint')} />
            </div>
        );
    }
    const table = (paper: boolean) => (
        <Table>
            <TableHeader>
                <TableRow>
                    <TableHead>{t('compliance.signatures.signer')}</TableHead>
                    <TableHead>{t('compliance.sign.meaning')}</TableHead>
                    <TableHead>{t('compliance.signatures.signed_at')}</TableHead>
                    {!recordType && <TableHead>{t('compliance.sign.record')}</TableHead>}
                    <TableHead>{t('compliance.signatures.action')}</TableHead>
                    <TableHead>{t('compliance.audit.reason')}</TableHead>
                    <TableHead>{t('compliance.signatures.content_hash')}</TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                {list.map((s) => (
                    <TableRow key={s.id}>
                        <TableCell>
                            <div>
                                <span className="block whitespace-nowrap font-medium">{s.printed_name}</span>
                                <span className="block text-xs text-muted-foreground">{s.username}{s.mfa && `, ${t('compliance.signatures.with_mfa')}`}</span>
                            </div>
                        </TableCell>
                        <TableCell>{meaning(s)}</TableCell>
                        <TableCell className="sm:whitespace-nowrap">
                            <div>
                                <span className="block">{s.local_time} {s.time_zone}</span>
                                <span className="block text-xs text-muted-foreground">{utc(s.signed_at)} UTC</span>
                            </div>
                        </TableCell>
                        {!recordType && <TableCell>{recordName(s.record_type, t)} {s.record_id !== 'current' && s.record_id}{s.current === false && <StatusBadge tone="warning" className="ml-2">{t('compliance.signatures.changed')}</StatusBadge>}</TableCell>}
                        <TableCell>{actionName(s.action)}</TableCell>
                        <TableCell className="max-w-64">{s.reason || <None />}</TableCell>
                        <TableCell>{paper ? <span className="font-mono">{s.record_hash.slice(0, 16)}</span> : <Hash value={s.record_hash} />}</TableCell>
                    </TableRow>
                ))}
            </TableBody>
        </Table>
    );
    return (
        <>
            <div className="rounded-lg border bg-card">{table(false)}</div>
            {printing && !recordType && <PrintSheet title={t('compliance.signatures.title')} facts={[[t('compliance.signatures.tab'), list.length]]}>{table(true)}</PrintSheet>}
        </>
    );
}
